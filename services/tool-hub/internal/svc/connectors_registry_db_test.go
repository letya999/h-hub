//go:build hhubdb

package svc

import (
	"database/sql"
	"reflect"
	"slices"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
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

func TestFlatCredentialRecipeDoesNotBlockStructuredReplacement(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	flats := map[string]string{
		"access": `{"registry":"remote","name":"flat-access","version":"1","executor":"remote-mcp","remote_url":"https://old.example/mcp","access":{"remote_endpoint":"https://old.example/mcp","headers":{"Authorization":"api_key"}},"digest":"old"}`,
		"oauth":  `{"registry":"remote","name":"flat-oauth","version":"1","executor":"remote-mcp","remote_url":"https://old.example/mcp","oauth":{"resource":"https://old.example/mcp"},"digest":"old"}`,
	}
	for part, flat := range flats {
		name := "flat-" + part
		insertFlatPublishedRecipe(t, db, name, flat)
		replacement := remoteReplacementRecipe(name)
		draft, err := store.Transaction(ctx, db, func(tx *sql.Tx) (recipeRevision, error) {
			return recordRecipeDraft(ctx, tx, recipeDraftInput{recipe: replacement, now: time.Now(), revision: true})
		})
		if err != nil || draft.state != recipeDraft || draft.supersedes != "" {
			t.Fatalf("%s replacement did not enter review: %+v, %v", part, draft, err)
		}
		err = store.ExecTransaction(ctx, db, func(tx *sql.Tx) error {
			return publishRecipe(ctx, tx, recipePublication{recipe: draft.recipe, draftDigest: draft.recipe.Digest,
				reviewer: "owner", grants: []string{"connectors.review"}, now: time.Now()})
		})
		if err != nil {
			t.Fatalf("%s replacement did not publish: %v", part, err)
		}
		assertReplacementStates(t, db, "remote:"+name+"@1", "remote:"+name+"@2")
	}
}

func insertFlatPublishedRecipe(t *testing.T, db *sql.DB, name, raw string) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), `INSERT INTO recipe_catalog(registry,name,version,digest,recipe,source_key)
		VALUES('remote',$1,'1','old',$2,'remote:'||$1)`, name, raw)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(t.Context(), `INSERT INTO fsm.machines(kind,id,state,actor)
		VALUES('connector-recipe','remote:'||$1||'@1','published','migration')`, name)
	if err != nil {
		t.Fatal(err)
	}
}

func remoteReplacementRecipe(name string) thv1.Recipe {
	endpoint := "https://" + name + ".example/mcp"
	access := &ev1.ConnectorAccess{
		ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: endpoint},
		ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "token"}},
	}
	return thv1.Recipe{Registry: "remote", Name: name, Version: "2", Source: endpoint,
		Packaging:    thv1.RecipePackaging{Kind: "remote", Endpoint: endpoint},
		Transport:    "streamable-http",
		Inventory:    thv1.RecipeInventory{Tools: map[string]string{"verified_value": "tools.use"}},
		Requirements: []thv1.RecipeRequirement{thv1.HTTPRequirement(access, "")}}
}

func assertReplacementStates(t *testing.T, db *sql.DB, oldRef, newRef string) {
	t.Helper()
	states := map[string]string{}
	for _, ref := range []string{oldRef, newRef} {
		var state string
		err := db.QueryRowContext(t.Context(), `SELECT state FROM fsm.machines
			WHERE kind='connector-recipe' AND id=$1`, ref).Scan(&state)
		if err != nil {
			t.Fatal(err)
		}
		states[ref] = state
	}
	if states[oldRef] != "superseded" || states[newRef] != recipePublished {
		t.Fatalf("replacement lifecycle states: %+v", states)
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
