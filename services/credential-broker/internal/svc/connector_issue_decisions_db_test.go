//go:build hhubdb && libsqlite3

package svc

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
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
	const invariant = "adr.credential-verdict.typed-result"
	testkit.Req(t, invariant)
	err = client.SettleConnectorUse(ctx, cv1.ConnectorOutcomeReq{Decision: lease.Decision, Result: cv1.ConnectorConfirmed})
	testkit.Deny(t, invariant, herrors.CodeOf(err) == herrors.CodeForbidden)
	observation := cv1.ConnectorOutcomeReq{Decision: lease.Decision, Result: cv1.ConnectorReviewRequired}
	for range 2 {
		if err := client.SettleConnectorUse(ctx, observation); err != nil {
			t.Fatal(err)
		}
	}
	var result, verification cv1.ConnectorOutcome
	if err := s.db.QueryRowContext(ctx, "SELECT result,verification FROM outcomes WHERE decision=?", lease.Decision).
		Scan(&result, &verification); err != nil || result != cv1.ConnectorRejected || verification != observation.Result {
		t.Fatalf("unverified peer lost its audit evidence: %q %q %v", result, verification, err)
	}
}

func TestConnectorAuditPersistsVerification(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.credential-verdict.typed-result")
	ctx := t.Context()
	for _, verification := range []cv1.ConnectorOutcome{cv1.ConnectorConfirmed, cv1.ConnectorAuthenticated} {
		s, req, proof := stagedConnectorIssueFixture(t)
		client, _, _ := connectorLeaseClients(t, s)
		req.Verify = true
		lease, err := client.AcquireConnector(ctx, req)
		if err != nil || lease.Fields["api_key"] != proof {
			t.Fatalf("issue verification lease: %v", err)
		}
		err = client.SettleConnectorUse(ctx, cv1.ConnectorOutcomeReq{Decision: lease.Decision, Result: cv1.ConnectorSucceeded})
		testkit.Deny(t, "adr.credential-verdict.typed-result", herrors.CodeOf(err) == herrors.CodeForbidden)
		observation := cv1.ConnectorOutcomeReq{Decision: lease.Decision, Result: verification}
		for range 2 {
			if err := client.SettleConnectorUse(ctx, observation); err != nil {
				t.Fatalf("record verification %q: %v", verification, err)
			}
		}
		var count int
		if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM outcomes WHERE decision=? AND result='succeeded' AND verification=?", lease.Decision, verification).Scan(&count); err != nil || count != 1 {
			t.Fatalf("verification %q was not recorded exactly once: %d %v", verification, count, err)
		}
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
	for _, result := range []cv1.ConnectorOutcome{cv1.ConnectorUncertain, cv1.ConnectorSucceeded, cv1.ConnectorSucceeded} {
		if err := c.SettleConnectorUse(ctx, cv1.ConnectorOutcomeReq{Decision: decision, Result: result}); err != nil {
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

func TestConnectorLeaseExpiryAndRevocationKeepDistinctEvidence(t *testing.T) {
	t.Parallel()
	const invariant = "adr.credential-application.typed-access"
	testkit.Req(t, invariant)
	ctx := t.Context()
	s, req, _ := connectorIssueFixture(t)
	var now atomic.Int64
	now.Store(s.deps.Now().Unix())
	s.deps.Now = func() time.Time { return time.Unix(now.Load(), 0) }
	client, _, _ := connectorLeaseClients(t, s)
	lease, err := client.AcquireConnector(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Revoke(ctx, cv1.RevokeReq{Lease: lease.Lease}); err == nil {
		t.Fatal("connector use could be settled outside its audited outcome state")
	}
	now.Add(int64(leaseTTL/time.Second) + 1)
	if err := s.sweepConnectorOutcomes(ctx); err != nil {
		t.Fatal(err)
	}
	if err := client.SettleConnectorUse(ctx, cv1.ConnectorOutcomeReq{Decision: lease.Decision, Result: cv1.ConnectorSucceeded}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.forgetConnectorCredential(ctx, req.Binding); err != nil {
		t.Fatal(err)
	}
	assertConnectorLeaseRefused(t, client, req)
	assertConnectorEvidenceKinds(t, s, req.Binding.Request, lease.Decision)
}

func assertConnectorEvidenceKinds(t *testing.T, s connectorFormOps, binding, decision string) {
	t.Helper()
	const query = `SELECT
		(SELECT COUNT(*) FROM audit_events WHERE ref=?1 AND event='connector-binding-revoked'),
		(SELECT COUNT(*) FROM audit_events WHERE ref=?2 AND event='connector-lease-expired'),
		(SELECT COUNT(*) FROM outcomes WHERE decision=?2 AND result='succeeded'),
		(SELECT COUNT(*) FROM audit_events WHERE ref IN (?1,?2) AND event='connector-provider-revoked')`
	var bindingCount, expiryCount, observationCount, providerCount int
	err := s.db.QueryRowContext(t.Context(), query, binding, decision).Scan(&bindingCount, &expiryCount, &observationCount, &providerCount)
	if err != nil || bindingCount != 1 || expiryCount != 1 || observationCount != 1 || providerCount != 0 {
		t.Fatalf("missing or conflated evidence: binding %d, expiry %d, observation %d, provider %d, error %v",
			bindingCount, expiryCount, observationCount, providerCount, err)
	}
}
