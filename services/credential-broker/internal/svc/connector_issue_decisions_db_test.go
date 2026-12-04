//go:build hhubdb && libsqlite3

package svc

import (
	"context"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestConnectorLeaseRefusesUnavailableAudit(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.credential-lifecycle.auditable-replay")
	s, req, _ := connectorIssueFixture(t)
	client, _, _ := connectorLeaseClients(t, s)
	if _, err := s.db.ExecContext(t.Context(), `CREATE TRIGGER deny_issuance BEFORE INSERT ON issue_decisions
		BEGIN SELECT RAISE(ABORT, 'fixture audit unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	got, err := client.AcquireConnector(t.Context(), req)
	testkit.Deny(t, "adr.credential-lifecycle.auditable-replay", err != nil && got.Decision == "" && got.Lease == "" && len(got.Fields) == 0)
	assertNoIssuedCredential(t, s)
}

func TestConnectorAuditRecordsUnverifiedPeer(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.credential-lifecycle.auditable-replay")
	ctx := t.Context()
	s, req, _ := connectorIssueFixture(t)
	client, _, _ := connectorLeaseClients(t, s)
	lease, err := client.AcquireConnector(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	observation := cv1.ConnectorOutcomeReq{Decision: lease.Decision, Result: cv1.ConnectorReviewRequired}
	for range 2 {
		if err := client.ObserveConnectorUse(ctx, observation); err != nil {
			t.Fatal(err)
		}
	}
	var result, verification string
	if err := s.db.QueryRowContext(ctx, "SELECT result,verification FROM outcomes WHERE decision=?", lease.Decision).
		Scan(&result, &verification); err != nil || result != cv1.ConnectorRejected || verification != observation.Result {
		t.Fatalf("unverified peer lost its audit evidence: %q %q %v", result, verification, err)
	}
}

func TestConnectorLeaseRechecksRevocationBeforeAuditing(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.credential-lifecycle.auditable-replay")
	s, req, _ := connectorIssueFixture(t)
	s.deps.CheckGrant = func(ctx context.Context, r sv1.CheckGrantReq) (sv1.CheckGrantResp, error) {
		if _, err := s.forgetConnectorCredential(ctx, req.Binding); err != nil {
			return sv1.CheckGrantResp{}, err
		}
		return allowTestConnectorGrant(ctx, r)
	}
	got, err := s.acquireConnector(t.Context(), req)
	testkit.Deny(t, "adr.credential-lifecycle.auditable-replay", err != nil && got.Lease == "" && len(got.Fields) == 0)
	state, err := s.connectorFormState(t.Context(), req.Binding)
	if err != nil || state.State != "rejected" {
		t.Fatalf("revocation did not run during authorization: %s %v", state.State, err)
	}
	assertNoIssuedCredential(t, s)
}

func assertNoIssuedCredential(t *testing.T, s connectorFormOps) {
	t.Helper()
	var count int
	if err := s.db.QueryRowContext(t.Context(), "SELECT count(*) FROM issue_decisions").Scan(&count); err != nil || count != 0 {
		t.Fatalf("unauthorized issuance left a decision: %d %v", count, err)
	}
	s.leases.mu.Lock()
	defer s.leases.mu.Unlock()
	if len(s.leases.byID) != 0 {
		t.Fatal("unauthorized issuance left a live lease")
	}
}

func assertConnectorOutcomeEvidence(t *testing.T, s connectorFormOps, c cv1.Client, decision string) {
	t.Helper()
	ctx := t.Context()
	var version, consumer, passport, state string
	err := s.db.QueryRowContext(ctx, `SELECT d.version,d.consumer,d.passport,m.state FROM issue_decisions d
		JOIN fsm_machines m ON m.kind='connector-issue' AND m.id=d.id WHERE d.id=?1`, decision).Scan(&version, &consumer, &passport, &state)
	if err != nil || version == "" || consumer != "egress-gateway" || passport == "" || state != "awaiting-outcome" {
		t.Fatalf("issuance did not record the selected version and consumer: %v", err)
	}
	for _, result := range []string{cv1.ConnectorUncertain, cv1.ConnectorSucceeded, cv1.ConnectorSucceeded} {
		if err := c.ObserveConnectorUse(ctx, cv1.ConnectorOutcomeReq{Decision: decision, Result: result}); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	err = s.db.QueryRowContext(ctx, `SELECT m.state,(SELECT count(*) FROM outcomes WHERE decision=m.id)
		FROM fsm_machines m WHERE m.kind='connector-issue' AND m.id=?1`, decision).Scan(&state, &count)
	if err != nil || state != "observed" || count != 2 {
		t.Fatalf("uncertain outcome or observed receipt was lost or replayed: %s %d %v", state, count, err)
	}
}
