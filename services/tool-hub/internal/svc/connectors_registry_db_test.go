//go:build hhubdb

package svc

import (
	"database/sql"
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestConnectorProjectionGuidesWithInstalledLocalRecipeReferences(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	local := thv1.Recipe{Registry: "reviewed", Name: "local-clock", Version: "1", Transport: "stdio",
		Packaging: thv1.RecipePackaging{Kind: "oci", Image: "clock@reviewed"}, Launch: thv1.RecipeLaunch{Argv: []string{"/clock"}}}
	remote := local
	remote.Name, remote.Launch.Hosts = "remote-clock", []string{"example.com"}
	for _, recipe := range []thv1.Recipe{remote, local} {
		publishCatalogFixture(t, db, recipe)
	}
	spec := specView{
		catalog: registry,
		Grants:  grantsView{Allow: []string{"connectors.manage"}},
		Tools: toolsView{Extended: []string{"connectors"}, Executors: map[string]thv1.ToolExecutor{
			"connectors": {Executor: "toolhub"},
		}},
	}
	s := &Server{db: db}
	p, err := projectSpec(ctx, s, "space", spec, "digest")
	if err != nil {
		t.Fatal(err)
	}
	if err := connectorRecipeGuidance(ctx, s, p); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(p.Extended, func(tool thv1.ToolInfo) bool { return tool.Name == "connectors_begin" })
	if i < 0 || !slices.Equal(p.Extended[i].CatalogReferences, []string{local.Ref()}) {
		t.Fatalf("connector tools do not reflect available local recipes: %+v", p.Extended)
	}
}

func TestRecipeVersionRetainsApprovedDigest(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	approved := thv1.Recipe{Registry: "reviewed", Name: "clock", Version: "1",
		Inventory: thv1.RecipeInventory{Tools: map[string]string{"now": "tools.use"}}}
	approved.Digest = approved.ContentDigest()
	for range 2 {
		if err := putRecipe(ctx, db, &approved); err != nil {
			t.Fatalf("idempotent import: %v", err)
		}
	}
	changed := approved
	changed.Inventory.Tools = map[string]string{"now": "workspace.write"}
	changed.Digest = changed.ContentDigest()
	if err := putRecipe(ctx, db, &changed); herrors.CodeOf(err) != herrors.CodeConflict {
		t.Fatalf("changed version: %v", err)
	}
	current, err := loadRecipe(ctx, db, approved.Ref())
	if err != nil || !reflect.DeepEqual(current, approved) {
		t.Fatalf("catalog changed: %+v, %v", current, err)
	}
}

func publishCatalogFixture(t *testing.T, db *sql.DB, recipe thv1.Recipe) {
	t.Helper()
	r := stageRecipeForTest(t, db, recipe)
	if err := store.ExecTransaction(t.Context(), db, func(tx *sql.Tx) error {
		return stepRecipe(t.Context(), tx, fsm.Request{ID: r.recipe.Ref(), Event: "publish", Actor: "test-fixture", At: time.Now()}, &r.recipe)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestToolsUseNeverAuthorizesConnectors(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "cap.connectors.use")
	ctx, db := toolDB(t)
	recipe := recipeLifecycleFixture()
	recipe.Inventory.Tools["read"] = "tools.use"
	recipe.Digest = recipe.ContentDigest()
	publishCatalogFixture(t, db, recipe)
	s := &Server{db: db}
	conn, err := createConnector(ctx, db, connectorMachine(), connectorCreate{owner: "owner", space: "space", target: "clock",
		key: recipe.Ref(), request: "approved", now: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	const invocation = "conn_clock_read"
	if err := persistConnectorActivation(ctx, s, connectorActivation{ID: conn.id, Mapping: map[string]string{invocation: "read"},
		Schemas: map[string]json.RawMessage{"read": json.RawMessage(`{"type":"object"}`)}}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name            string
		grants, targets []string
		allowed         bool
	}{
		{name: "platform and lifecycle grants", grants: []string{"tools.use", "connectors.manage"}, targets: []string{"clock"}},
		{name: "missing target selection", grants: []string{thv1.ConnectorUse}},
		{name: "empty target selection", grants: []string{thv1.ConnectorUse}, targets: []string{}},
		{name: "different target selection", grants: []string{thv1.ConnectorUse}, targets: []string{"other"}},
		{name: "invocation grant and selected target", grants: []string{thv1.ConnectorUse}, targets: []string{"clock"}, allowed: true},
	}
	for _, tc := range cases {
		spec := specView{Grants: grantsView{Allow: tc.grants}, Tools: thv1.Selection{Core: []string{"connectors"}, Connectors: tc.targets}}
		resolved, err := resolveToolsetSpec(ctx, s, toolsetResolve{spec: spec, space: "space", name: "connectors"})
		if err != nil {
			t.Fatal(err)
		}
		catalog := resolved.toolsCatalog()
		grants := resolved.granted()
		projection, err := catalog.Project(resolved.Tools, grants)
		if err != nil {
			t.Fatal(err)
		}
		visible := slices.ContainsFunc(projection.Core, func(tool thv1.ToolInfo) bool { return tool.Name == invocation })
		allowed, _, _ := catalog.DecideToolRights(map[string]bool{"connectors": true}, grants, "connectors", invocation)
		if allowed != tc.allowed || visible != tc.allowed {
			t.Errorf("%s: projected=%v admitted=%v, want %v", tc.name, visible, allowed, tc.allowed)
		}
		if !tc.allowed {
			testkit.Deny(t, "cap.connectors.use", !allowed && !visible)
		}
	}
}
