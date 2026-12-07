//go:build hhubdb && libsqlite3

package svc

import (
	"strings"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestConnectorFormLifecycleExpires(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.credential-lifecycle.auditable-replay")
	ops := connectorFormTestBroker(t)
	now := ops.deps.Now()
	ops.deps.Now = func() time.Time { return now }
	ready := stageLifecycleCredential(t, ops, "req-lifecycle-ready")
	pending := stageLifecycleCredential(t, ops, "req-lifecycle-pending")
	if state, err := ops.settleConnectorForm(t.Context(), cv1.SettleConnectorFormReq{Binding: ready, Outcome: cv1.ConnectorConfirmed}); err != nil || state.State != "ready" {
		t.Fatalf("activate ready credential: %s %v", state.State, err)
	}
	now = now.Add(2 * time.Minute)
	count, err := connectorFormMachine.Sweep(t.Context(), ops.db, now, 10, clearConnectorIntake)
	if err != nil || count != 1 {
		t.Fatalf("expiry moved %d intakes: %v", count, err)
	}
	expired, err := ops.loadConnectorForm(t.Context(), pending.Request)
	if err != nil || expired.state != "expired" || len(expired.version.material)+len(expired.ticket) != 0 {
		t.Fatalf("expired intake kept material or the wrong state: %v", err)
	}
	var discarded bool
	if err := ops.db.QueryRowContext(t.Context(), `SELECT v.material IS NULL FROM connector_versions v
		JOIN connector_bindings b ON b.candidate_version=v.id WHERE b.request=?1`, pending.Request).Scan(&discarded); err != nil || !discarded {
		t.Fatalf("expire did not discard the staged version: %v", err)
	}
	_, err = ops.acquireConnector(t.Context(), cv1.AcquireConnectorReq{Binding: pending, Verify: true})
	testkit.Deny(t, "adr.credential-lifecycle.auditable-replay", herrors.CodeOf(err) == herrors.CodeForbidden)
	if _, err := ops.settleConnectorForm(t.Context(), cv1.SettleConnectorFormReq{Binding: ready, Outcome: cv1.ConnectorRejected}); herrors.CodeOf(err) != herrors.CodeConflict {
		t.Fatal("a late failed verification revoked a published credential")
	}
	lease, err := ops.acquireConnector(t.Context(), cv1.AcquireConnectorReq{Binding: ready})
	if err != nil || lease.Fields["value"] != "synthetic-intake" {
		t.Fatalf("published credential unavailable: %v", err)
	}
	assertRevokedBindingPreservesAccount(t, ops, ready)
}

func stageLifecycleCredential(t *testing.T, ops connectorFormOps, request string) cv1.ConnectorBinding {
	t.Helper()
	binding := cv1.ConnectorBinding{Request: request, Owner: "owner", Space: "space", Recipe: "connector", Scope: "scope"}
	form, err := ops.openConnectorForm(t.Context(), cv1.OpenConnectorFormReq{Binding: binding, Loopback: true, ExpiresAt: ops.deps.Now().Add(time.Minute).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	submit := cv1.SubmitConnectorFormReq{Request: request, BrowserTicket: form.BrowserTicket, Loopback: true}
	sealBrokerForm(t, ops, &submit, map[string]string{"value": "synthetic-intake"})
	if state, err := ops.submitConnectorForm(t.Context(), submit); err != nil || state.State != "pending" {
		t.Fatalf("stage credential: %s %v", state.State, err)
	}
	return binding
}

func TestBrokerRejectsUnknownSchemaWatermark(t *testing.T) {
	t.Parallel()
	ops := connectorFormTestBroker(t)
	ctx := t.Context()
	if version, err := schemaVersion(ctx, ops.db); err != nil || version != 1 {
		t.Fatalf("installed schema version is %d: %v", version, err)
	}
	if _, err := ops.db.ExecContext(ctx, `UPDATE meta SET value='2' WHERE key='schema_version'`); err != nil {
		t.Fatal(err)
	}
	db, err := Open(ctx, ops.deps.DBPath, connectorFormTestKey)
	if db != nil {
		if closeErr := db.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		t.Fatal("startup returned a handle with an unknown schema version")
	}
	if err == nil || !strings.Contains(err.Error(), "schema version 2 exceeds migration head 1") {
		t.Fatalf("startup accepted an unknown schema version: %v", err)
	}
}

func assertRevokedBindingPreservesAccount(t *testing.T, ops connectorFormOps, binding cv1.ConnectorBinding) {
	t.Helper()
	if _, err := ops.forgetConnectorCredential(t.Context(), binding); err != nil {
		t.Fatal(err)
	}
	if _, err := ops.acquireConnector(t.Context(), cv1.AcquireConnectorReq{Binding: binding}); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatal("a revoked binding issued the account")
	}
	var retained bool
	if err := ops.db.QueryRowContext(t.Context(), `SELECT length(v.material)>0 FROM connector_bindings b
		JOIN connector_accounts a ON a.id=b.account JOIN connector_versions v ON v.id=a.active_version
		WHERE b.request=?1`, binding.Request).Scan(&retained); err != nil || !retained {
		t.Fatalf("binding revocation erased the account's published version: %v", err)
	}
}
