//go:build hhubdb

package svc

import (
	"reflect"
	"testing"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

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
