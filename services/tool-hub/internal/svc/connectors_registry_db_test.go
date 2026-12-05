//go:build hhubdb

package svc

import (
	"database/sql"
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
	if i < 0 {
		t.Fatal("the admitted connector tool is missing")
	}
	if refs := p.Extended[i].CatalogReferences; !slices.Equal(refs, []string{local.Ref()}) {
		t.Fatalf("connector tool references do not reflect available local recipes: %q", refs)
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

func TestLegacyCatalogRewriteKeepsTheApprovedDigest(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	const approvedDigest = "stored-approval"
	const old = `{"registry":"operator","name":"fixture","version":"1","image":"repo/fixture@sha256:old","executor":"mcp","argv":["/fixture"],"inventory":"reviewed-tools","tools":{"read":"tools.use"},"hosts":[],"secret_fields":[],"digest":"stored-approval"}`
	_, err := db.ExecContext(ctx, `INSERT INTO recipe_catalog(registry,name,version,digest,recipe) VALUES
		('operator','fixture','1',$1,$2)`, approvedDigest, old)
	if err != nil {
		t.Fatal(err)
	}
	current, err := loadRecipe(ctx, db, "operator:fixture@1")
	if err != nil || !current.Compatible() || current.Digest != approvedDigest {
		t.Fatalf("read old catalog row: %v", err)
	}
	reimport := thv1.Recipe{Registry: "operator", Name: "fixture", Version: "1", Transport: "stdio",
		Packaging: thv1.RecipePackaging{Kind: "oci", Image: "repo/fixture@sha256:old"},
		Launch:    thv1.RecipeLaunch{Argv: []string{"/fixture"}},
		Inventory: thv1.RecipeInventory{Digest: "reviewed-tools", Tools: map[string]string{"read": "tools.use"}}}
	reimport.Digest = reimport.ContentDigest()
	if err := putRecipe(ctx, db, &reimport); err != nil || reimport.Digest != approvedDigest {
		t.Fatalf("import changed the stored approval: %v", err)
	}
	var structured bool
	err = db.QueryRowContext(ctx, `SELECT recipe ? 'packaging' AND NOT recipe ? 'executor' AND recipe->>'digest'=digest
		FROM recipe_catalog WHERE name='fixture'`).Scan(&structured)
	if err != nil || !structured {
		t.Fatalf("catalog serialization was not updated: %v", err)
	}
}

func TestRetiredAccessCannotBlockTheApprovedCatalog(t *testing.T) {
	t.Parallel()
	const invariant = "adr.credential-application.typed-access"
	testkit.Req(t, invariant)
	ctx, db := toolDB(t)
	approved := thv1.Recipe{Registry: "reviewed", Name: "approved", Version: "1", Transport: "stdio",
		Packaging: thv1.RecipePackaging{Kind: "oci", Image: "clock@reviewed"}, Launch: thv1.RecipeLaunch{Argv: []string{"/clock"}}}
	approved.Digest = approved.ContentDigest()
	publishCatalogFixture(t, db, approved)
	const retired = `{"registry":"remote","name":"retired","version":"1","packaging":{"kind":"remote"},"requirements":[{"id":"http","auth":[{"kind":"basic","http":{"basic":{"username":"user","password":"pass"}}}]}]}`
	if _, err := db.ExecContext(ctx, `INSERT INTO recipe_catalog(registry,name,version,digest,recipe) VALUES ('remote','retired','1','old',$1)`, retired); err != nil {
		t.Fatal(err)
	}
	got, err := installedRecipes(ctx, db)
	if err != nil || len(got) != 1 || got[0].Digest != approved.Digest {
		t.Fatalf("retired access stopped the approved catalog: %v", err)
	}
	_, err = loadRecipe(ctx, db, "remote:retired@1")
	testkit.Deny(t, invariant, err != nil)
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
