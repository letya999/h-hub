//go:build hhubdb

package svc

import (
	"reflect"
	"slices"
	"testing"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestConnectorProjectionGuidesWithInstalledLocalRecipeReferences(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	local := thv1.Recipe{Registry: "reviewed", Name: "local-clock", Version: "1", Transport: "stdio",
		Packaging: thv1.RecipePackaging{Kind: "oci", Image: "clock@reviewed"}, Launch: thv1.RecipeLaunch{Argv: []string{"/clock"}}}
	remote := local
	remote.Name, remote.Launch.Hosts = "remote-clock", []string{"example.com"}
	for _, recipe := range []thv1.Recipe{remote, local} {
		recipe.Digest = recipe.ContentDigest()
		if err := putRecipe(ctx, db, &recipe); err != nil {
			t.Fatal(err)
		}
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
