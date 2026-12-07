//go:build hhubdb && libsqlite3

package svc

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	"github.com/letya999/h-hub/shared/store"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestCredentialCandidatesExpireIndependentlyOfForm(t *testing.T) {
	t.Parallel()
	const proof = "adr.credential-lifecycle.auditable-replay"
	testkit.Req(t, proof)
	s := connectorFormTestBroker(t)
	now := time.Now().Truncate(time.Second)
	s.deps.Now = func() time.Time { return now }
	staged := expiryForm(t, s, "staged")
	if status, err := s.submitConnectorForm(t.Context(), staged); err != nil || status.State != "pending" {
		t.Fatalf("submit staged candidate: %s %v", status.State, err)
	}
	writing := expiryForm(t, s, "writing")
	seedWritingCandidate(t, s, writing.Request)

	if err := expireCredentialCandidates(t.Context(), s.Server, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	assertExpiredCandidate(t, s, staged.Request, 0)
	assertExpiredCandidate(t, s, writing.Request, 1)
	if err := expireCredentialCandidates(t.Context(), s.Server, now.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	assertExpiredCandidate(t, s, writing.Request, 1)
}

func expiryForm(t *testing.T, s connectorFormOps, name string) cv1.SubmitConnectorFormReq {
	t.Helper()
	b := cv1.ConnectorBinding{Request: "expiry-" + name, Owner: "owner", Space: "space",
		Recipe: "remote:proof@1", Scope: "scope-" + name, Fields: "api_key"}
	plan := cv1.ConnectorBindingPlan{Target: "fixture", Connector: "connector-" + name, Digest: strings.Repeat("a", 64),
		Requirement: "api", Provider: "https://issuer.example", Purpose: strings.Repeat("b", 64),
		Destination: "https://issuer.example/mcp", Operation: "mcp", Consumer: "egress-gateway"}
	form := openAccountForm(t, s, b, plan)
	sealBrokerForm(t, s, &form, map[string]string{"api_key": "synthetic-value"})
	return form
}

func seedWritingCandidate(t *testing.T, s connectorFormOps, request string) {
	t.Helper()
	f, err := s.loadConnectorForm(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	err = store.ExecTransaction(t.Context(), s.db, func(tx *sql.Tx) error {
		return recordSourcedConnectorAccount(t.Context(), tx, f, connectorVersion{source: "system", state: "writing", material: []byte("synthetic-sealed")})
	})
	if err != nil {
		t.Fatal(err)
	}
}

func assertExpiredCandidate(t *testing.T, s connectorFormOps, request string, wantDeletions int) {
	t.Helper()
	var binding, version string
	var noMaterial bool
	var deletions int
	err := s.db.QueryRowContext(t.Context(), `SELECT binding.state, version.state, v.material IS NULL,
		(SELECT count(*) FROM fsm_outbox o WHERE o.machine_id=v.id AND o.topic=?2 AND o.done_at IS NULL)
		FROM connector_bindings b JOIN connector_versions v ON v.id=b.candidate_version
		JOIN fsm_machines binding ON binding.id=b.request AND binding.kind='credential-binding'
		JOIN fsm_machines version ON version.id=v.id AND version.kind='credential-version'
		WHERE b.request=?1`, request, deleteKeyringDraft).Scan(&binding, &version, &noMaterial, &deletions)
	if err != nil || binding != "revoked" || version != "discarded" || !noMaterial || deletions != wantDeletions {
		t.Fatalf("expired %s: binding=%s version=%s noMaterial=%v pendingDeletions=%d: %v",
			request, binding, version, noMaterial, deletions, err)
	}
}
