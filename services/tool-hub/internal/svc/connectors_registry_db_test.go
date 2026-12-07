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

func TestConnectorProjectionRequiresExplicitSelection(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	recipe := recipeLifecycleFixture()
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
	for _, targets := range [][]string{nil, {}, {"another-clock"}, {"clock"}} {
		projected, err := connectorToolset(ctx, s, "space", thv1.Selection{Connectors: targets})
		if err != nil {
			t.Fatal(err)
		}
		visible := slices.ContainsFunc(projected.Tools, func(tool toolDef) bool { return tool.Name == invocation })
		if want := slices.Contains(targets, "clock"); visible != want {
			t.Errorf("targets %q projected connector = %v, want %v", targets, visible, want)
		}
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
