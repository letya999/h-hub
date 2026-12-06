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

func TestRetiredAccessCannotBlockTheApprovedCatalog(t *testing.T) {
	t.Parallel()
	const invariant = "adr.credential-application.typed-access"
	testkit.Req(t, invariant)
	ctx, db := toolDB(t)
	approved := recipeLifecycleFixture()
	publishCatalogFixture(t, db, approved)
	const retired = `{"registry":"remote","name":"retired","version":"1","packaging":{"kind":"remote"},"requirements":[{"id":"http","auth":[{"kind":"basic","http":{"basic":{"username":"user","password":"pass"}}}]}]}`
	for name, body := range map[string]string{"retired": retired, "flat": `{"registry":"remote","name":"flat","version":"1","argv":[]}`} {
		if _, err := db.ExecContext(ctx, `WITH old_recipe AS (INSERT INTO recipe_catalog(registry,name,version,digest,recipe)
			VALUES ('remote',$1,'1','old',$2) RETURNING recipe_ref)
			INSERT INTO fsm.machines(kind,id,state,version,updated_at) SELECT 'connector-recipe',recipe_ref,'published',1,now() FROM old_recipe`, name, body); err != nil {
			t.Fatal(err)
		}
	}
	got, err := installedRecipes(ctx, db)
	if err != nil || len(got) != 1 || got[0].Digest != approved.Digest {
		t.Fatalf("retired access stopped the approved catalog: %v", err)
	}
	_, err = loadRecipe(ctx, db, "remote:retired@1")
	testkit.Deny(t, invariant, herrors.CodeOf(err) == herrors.CodeInvalid)
	s := &Server{db: db}
	for target, key := range map[string]string{"flat": "remote:flat@1", "clock": approved.Ref()} {
		conn, err := createConnector(ctx, db, connectorMachine(), connectorCreate{owner: "owner", space: "space", target: target, key: key, request: target, now: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		if err := persistConnectorActivation(ctx, s, connectorActivation{ID: conn.id, Mapping: map[string]string{"conn_" + target + "_read": "read"},
			Schemas: map[string]json.RawMessage{"read": json.RawMessage(`{"type":"object"}`)}}); err != nil {
			t.Fatal(err)
		}
	}
	projected, err := connectorToolset(ctx, s, "space", thv1.Selection{})
	if err != nil || len(projected.Tools) != len(registry["connectors"].Tools)+1 ||
		!slices.ContainsFunc(projected.Tools, func(tool toolDef) bool { return tool.Name == "conn_clock_read" }) {
		t.Fatalf("old connector blocked the approved projection: %v", err)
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
