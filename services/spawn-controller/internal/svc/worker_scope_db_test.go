//go:build hhubdb

package svc

import (
	"testing"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/spawn-controller/internal/worker"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestConnectorScopeSealCountsCurrentWorkersAndRefusesClaims(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	fixture, db, _ := ensureSvc(t, ctx)
	s := fixture.s
	space := newID("space")
	seedRuntimeState(t, ctx, s, space, newID("rt"), "warm")
	claim := worker.Claim{Key: worker.Key{Owner: "owner-a", Space: space, Profile: "connector",
		Digest: "new-passport", Scope: "connector/active-connector"}, Image: "test-image", Lease: "test-lease"}
	registry := worker.New(db, time.Now, wv1.Limits{MaxPerUser: 2, MaxTotal: 2})
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	w, err := registry.Reserve(ctx, tx, claim)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	req := sv1.VerifyWorkerReq{Owner: claim.Owner, Space: space, Scope: claim.Scope}
	keys, active, err := sealAndReadWorkerScope(s, ctx, req)
	if err != nil || !active || len(keys) != 1 || !keys[w.ID] {
		t.Fatalf("sealed scope: workers=%v active=%t, err=%v", keys, active, err)
	}
	check, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Rollback() //nolint:errcheck // read-only test transaction
	if err := requireOpenWorkerScope(ctx, check, space, claim.Scope); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("sealed scope allowed another claim: %v", err)
	}
	if err := requireOpenWorkerScope(ctx, check, space, "connector/other-connector"); err != nil {
		t.Fatalf("unrelated scope rejected: %v", err)
	}
}
