//go:build hhubdb

package svc

import (
	"encoding/json"
	"testing"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestCheckGrantReadsTheCurrentOwnerPassport(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	fx, db, _ := ensureSvc(t, ctx)
	space := newID("space")
	seedRuntimeState(t, ctx, fx.s, space, newID("rt"), "absent")
	var owner string
	if err := db.QueryRowContext(ctx, "SELECT owner FROM spaces WHERE id=$1", space).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	req := sv1.CheckGrantReq{Owner: owner, Space: space, Capabilities: []string{"connectors.manage"}}
	update := func(grants GrantsPassport, digest string, targets ...string) {
		t.Helper()
		spec, err := json.Marshal(Passports{SchemaVersion: 2, Grants: grants, Tools: ToolsPassport{Connectors: targets}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, "UPDATE spaces SET spec=$2,digest=$3 WHERE id=$1", space, spec, digest); err != nil {
			t.Fatal(err)
		}
	}
	update(GrantsPassport{Allow: []string{"tools.use", "connectors.manage"}}, "fixture-approved")
	if got, err := checkGrantOp(fx.s.db, ctx, req); err != nil || got.Passport != "fixture-approved" {
		t.Fatalf("current passport was refused: %v", err)
	}
	foreign := req
	foreign.Owner = "other-owner"
	if _, err := checkGrantOp(fx.s.db, ctx, foreign); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("checked the passport of another owner: %v", err)
	}
	update(GrantsPassport{Allow: []string{"tools.use"}}, "fixture-revoked")
	_, err := checkGrantOp(fx.s.db, ctx, req)
	testkit.Deny(t, "adr.connector-credential-accounts.independent-binding", herrors.CodeOf(err) == herrors.CodeForbidden)
	req.ConnectorTarget, req.Capabilities = "fixture", []string{"workspace.read"}
	update(GrantsPassport{Allow: []string{"connectors.use", "workspace.read"}}, "fixture-use", "fixture")
	if got, err := checkGrantOp(fx.s.db, ctx, req); err != nil || got.Passport != "fixture-use" {
		t.Fatalf("selected connector use was refused: %v", err)
	}
	update(GrantsPassport{Allow: []string{"connectors.use", "workspace.read"}}, "fixture-unselected", "different")
	if _, err := checkGrantOp(fx.s.db, ctx, req); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("unselected connector received a lease: %v", err)
	}
	update(GrantsPassport{Allow: []string{"connectors.use"}}, "fixture-missing-read", "fixture")
	if _, err := checkGrantOp(fx.s.db, ctx, req); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("connector lease bypassed its specialized grant: %v", err)
	}
	update(GrantsPassport{Allow: []string{"tools.use", "workspace.read"}}, "fixture-missing-use", "fixture")
	if _, err := checkGrantOp(fx.s.db, ctx, req); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("platform use authorized a connector lease: %v", err)
	}
}
