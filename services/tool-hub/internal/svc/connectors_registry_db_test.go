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
	local := thv1.Recipe{Registry: "reviewed", Name: "local-clock", Version: "1"}
	remote := thv1.Recipe{Registry: "reviewed", Name: "remote-clock", Version: "1", Hosts: []string{"example.com"}}
	for _, recipe := range []thv1.Recipe{remote, local} {
		recipe.Digest = recipeDigest(recipe)
		if err := putRecipe(ctx, db, recipe); err != nil {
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
	if refs := p.Extended[i].CatalogReferences; !slices.Equal(refs, []string{recipeKey(local)}) {
		t.Fatalf("connector tool references do not reflect available local recipes: %q", refs)
	}
}

func TestRecipeVersionRetainsApprovedDigest(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	approved := thv1.Recipe{Registry: "reviewed", Name: "clock", Version: "1", Tools: map[string]string{"now": "tools.use"}}
	approved.Digest = recipeDigest(approved)
	for range 2 {
		if err := putRecipe(ctx, db, approved); err != nil {
			t.Fatalf("idempotent import: %v", err)
		}
	}
	changed := approved
	changed.Tools = map[string]string{"now": "workspace.write"}
	changed.Digest = recipeDigest(changed)
	if err := putRecipe(ctx, db, changed); herrors.CodeOf(err) != herrors.CodeConflict {
		t.Fatalf("changed version: %v", err)
	}
	current, err := loadRecipe(ctx, db, recipeKey(approved))
	if err != nil || !reflect.DeepEqual(current, approved) {
		t.Fatalf("catalog changed: %+v, %v", current, err)
	}
}
