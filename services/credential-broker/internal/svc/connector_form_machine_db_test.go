//go:build hhubdb && libsqlite3

package svc

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/seal"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestConnectorFormLifecycleMigratesAndExpires(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.credential-lifecycle.auditable-replay")
	db := openLegacyIntakeFixture(t)
	now := time.Now().Truncate(time.Second)
	sealer, err := seal.New(make([]byte, seal.KeyLen))
	if err != nil {
		t.Fatal(err)
	}
	ops := connectorFormOps{New("credential-broker", db, Deps{Sealer: sealer, Now: func() time.Time { return now }, CheckGrant: allowTestConnectorGrant}, nil)}
	ready := legacyCredentialIntake(t, ops, "req-import-ready", now, now.Unix())
	pending := legacyCredentialIntake(t, ops, "req-import-pending", now, nil)
	if err := migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	lease, err := ops.acquireConnector(t.Context(), cv1.AcquireConnectorReq{Binding: ready})
	if err != nil || lease.Fields["value"] != "synthetic-intake" {
		t.Fatalf("migration lost a published credential: %v", err)
	}
	now = now.Add(2 * time.Minute)
	count, err := connectorFormMachine.Sweep(t.Context(), db, now, 10, clearConnectorIntake)
	if err != nil || count != 1 {
		t.Fatalf("expiry moved %d intakes: %v", count, err)
	}
	expired, err := ops.loadConnectorForm(t.Context(), pending.Request)
	if err != nil || expired.state != "expired" || len(expired.version.material)+len(expired.ticket) != 0 {
		t.Fatalf("expired intake kept material or the wrong state: %v", err)
	}
	var discarded bool
	if err := db.QueryRowContext(t.Context(), `SELECT v.material IS NULL FROM connector_versions v
		JOIN connector_bindings b ON b.candidate_version=v.id WHERE b.request=?1`, pending.Request).Scan(&discarded); err != nil || !discarded {
		t.Fatalf("expire did not discard the staged version: %v", err)
	}
	_, err = ops.acquireConnector(t.Context(), cv1.AcquireConnectorReq{Binding: pending, Verify: true})
	testkit.Deny(t, "adr.credential-lifecycle.auditable-replay", herrors.CodeOf(err) == herrors.CodeForbidden)
	if _, err := ops.settleConnectorForm(t.Context(), cv1.SettleConnectorFormReq{Binding: ready, Outcome: cv1.ConnectorRejected}); herrors.CodeOf(err) != herrors.CodeConflict {
		t.Fatal("a late failed verification revoked a published credential")
	}
	assertRevokedBindingPreservesAccount(t, ops, ready)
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

func openLegacyIntakeFixture(t *testing.T) *sql.DB {
	t.Helper()
	db, err := openDB(filepath.Join(t.TempDir(), "broker.db"), connectorFormTestKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	migrationsBeforeLifecycle, err := fs.Glob(migrations, "migrations/000[1-6]_*.sql")
	if err != nil || len(migrationsBeforeLifecycle) != 6 {
		t.Fatalf("find preceding migrations: %v", err)
	}
	for i, path := range migrationsBeforeLifecycle {
		raw, err := migrations.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := applyOne(t.Context(), db, i+1, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func legacyCredentialIntake(t *testing.T, ops connectorFormOps, request string, now time.Time, verified any) cv1.ConnectorBinding {
	t.Helper()
	binding := cv1.ConnectorBinding{Request: request, Owner: "owner", Space: "space", Recipe: "connector", Scope: "scope"}
	blob, err := ops.deps.Sealer.Seal(connectorSealPurpose, binding.Request, []byte("synthetic-intake"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ops.db.ExecContext(t.Context(), `INSERT INTO connector_forms
		(request,owner,space,recipe,repository,telegram_user,telegram_bot,expires_at,submitted_at,verified_at,sealed)
		VALUES(?1,?2,?3,?4,?5,10,20,?6,?7,?8,?9)`, binding.Request, binding.Owner, binding.Space, binding.Recipe,
		binding.Scope, now.Add(time.Minute).Unix(), now.Unix(), verified, blob); err != nil {
		t.Fatal(err)
	}
	return binding
}
