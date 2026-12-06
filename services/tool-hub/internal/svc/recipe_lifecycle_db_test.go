//go:build hhubdb

package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
	"github.com/letya999/h-hub/shared/testkit"
)

func recipeLifecycleFixture() thv1.Recipe {
	r := thv1.Recipe{Registry: "fixture", Name: "clock", Version: "1", Transport: "stdio",
		Packaging: thv1.RecipePackaging{Kind: "oci", Image: "docker.io/library/alpine@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab"},
		Launch:    thv1.RecipeLaunch{Argv: []string{"/clock"}}, Inventory: thv1.RecipeInventory{Tools: map[string]string{"read": "connectors.manage"}}}
	r.Digest = r.ContentDigest()
	return r
}

func TestRecipeLifecycleMigrationPreservesApprovedConnections(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, _ := testkit.TempDatabase(t)
	if err := fsm.EnsureSchema(ctx, db, "fsm"); err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateThrough(ctx, db, Migrations(), "migrations", 20); err != nil {
		t.Fatal(err)
	}
	r := recipeLifecycleFixture()
	if err := putRecipe(ctx, db, &r); err != nil {
		t.Fatal(err)
	}
	unused := r
	unused.Version = "2"
	unused.Digest = unused.ContentDigest()
	if err := putRecipe(ctx, db, &unused); err != nil {
		t.Fatal(err)
	}
	conn, err := createConnector(ctx, db, connectorMachine(), connectorCreate{owner: "owner", space: "space", target: "clock", key: r.Ref(), request: "approval", now: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ExecTransaction(ctx, db, func(tx *sql.Tx) error {
		return connectorMachine().Transition(ctx, tx, fsm.Request{ID: conn.id, Event: "activate", Actor: "probe"}, nil)
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx, db, Migrations(), "migrations"); err != nil {
		t.Fatal(err)
	}
	active, err := connectorSlot(ctx, db, "owner", "space", "clock")
	if err != nil || active.state != "live" || active.key != r.Ref() {
		t.Fatalf("migration changed the active connection: %+v, %v", active, err)
	}
	stored, err := recipeRevisionByRef(ctx, db, active.key)
	if err != nil || stored.state != recipePublished || stored.recipe.Digest != r.Digest {
		t.Fatalf("migration changed the live recipe: %+v, %v", stored, err)
	}
	state, err := recipeMachine.State(ctx, db, unused.Ref())
	if err != nil || state != recipeDraft {
		t.Fatalf("unreferenced recipe state = %s, %v", state, err)
	}
}

func TestRecipePublicationRequiresReviewAndKeepsEarlierRevision(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	first := stageRecipeForTest(t, db, recipeLifecycleFixture())
	p := recipePublication{recipe: first.recipe, draftDigest: first.recipe.Digest, reviewer: "owner", now: time.Now()}
	apply := func(p recipePublication) error {
		return store.ExecTransaction(ctx, db, func(tx *sql.Tx) error { return publishRecipe(ctx, tx, p) })
	}
	if err := apply(p); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("publish without connectors.review: %v", err)
	}
	if state, err := recipeMachine.State(ctx, db, first.recipe.Ref()); err != nil || state != recipeDraft {
		t.Fatalf("denied publication moved the recipe to %q: %v", state, err)
	}
	p.grants = []string{"connectors.review"}
	if err := apply(p); err != nil {
		t.Fatal(err)
	}
	changed := first.recipe
	changed.Launch.Argv = []string{"/clock-v2"}
	changed.Launch.Environment = []string{"ZONE=UTC"}
	next := stageRecipeForTest(t, db, changed)
	if next.state != recipeDraft || next.supersedes != first.recipe.Ref() || !slices.Equal(next.differences, []string{"environment", "launch"}) {
		t.Fatalf("changed source revision: %+v", next)
	}
	if err := apply(recipePublication{recipe: next.recipe, draftDigest: next.recipe.Digest, reviewer: p.reviewer, grants: p.grants, now: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if repeated := stageRecipeForTest(t, db, changed); repeated.recipe.Ref() != next.recipe.Ref() || repeated.state != recipePublished {
		t.Fatalf("reimport of the same content replaced its published revision: %+v", repeated)
	}
	old, err := recipeRevisionByRef(ctx, db, first.recipe.Ref())
	if err != nil || old.state != "superseded" || old.recipe.Digest != first.recipe.Digest {
		t.Fatalf("earlier connection revision: %+v, %v", old, err)
	}
	if err := store.ExecTransaction(ctx, db, func(tx *sql.Tx) error {
		return retireRecipe(ctx, tx, next.recipe.Ref(), p.reviewer, time.Now())
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ExecTransaction(ctx, db, func(tx *sql.Tx) error {
		return requirePublishedRecipe(ctx, tx, next.recipe.Ref())
	}); herrors.CodeOf(err) != herrors.CodeStale {
		t.Fatalf("retired recipe admitted a new connection: %v", err)
	}
}

func TestImportedGitLinkSelectsAnUnpublishedDraft(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	recipe := recipeLifecycleFixture()
	commit := strings.Repeat("a", 40)
	recipe.Source = "https://codeload.github.com/example/fixture/tar.gz/" + commit
	lock := wv1.PackageLock{URL: recipe.Source, SHA256: strings.Repeat("b", 64), Base: recipe.Packaging.Image,
		Git: &wv1.GitBuildInput{Commit: commit}}
	recipe.Packaging = thv1.RecipePackaging{Kind: "git", Lock: lock.Key(), Commit: commit, Build: &lock}
	staged := stageRecipeForTest(t, db, recipe)
	draft, err := gitRecipeDraft(ctx, db, "example/fixture", commit)
	review := reviewForRevision(thv1.ConnectorReview{}, draft)
	if err != nil || review.Installed || review.DraftDigest != staged.recipe.Digest {
		t.Fatalf("Git link did not select its draft for review: %v", err)
	}
}

func stageRecipeForTest(t *testing.T, db *sql.DB, recipe thv1.Recipe) recipeRevision {
	t.Helper()
	r, err := store.Transaction(t.Context(), db, func(tx *sql.Tx) (recipeRevision, error) {
		return recordRecipeDraft(t.Context(), tx, recipeDraftInput{recipe: recipe, now: time.Now(), revision: true})
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestShippedRecipeStartupRejectsMismatchedDigest(t *testing.T) {
	t.Parallel()
	const invariant = "adr.shipped-recipe-folder.release-reviewed"
	testkit.Req(t, invariant)
	ctx, db := toolDB(t)
	good := recipeLifecycleFixture()
	bad := good
	bad.Launch.Argv = []string{"/changed"}
	folder := fstest.MapFS{"clock.json": {Data: recipeFile(t, good)}, "mismatch.json": {Data: recipeFile(t, bad)}}
	err := LoadShippedRecipes(ctx, db, folder, time.Now())
	testkit.Deny(t, invariant, herrors.CodeOf(err) == herrors.CodeStale)
	_, err = loadRecipe(ctx, db, "platform:clock@1")
	if herrors.CodeOf(err) != herrors.CodeNotFound {
		t.Fatalf("invalid folder partially applied: %v", err)
	}
	delete(folder, "mismatch.json")
	if err := LoadShippedRecipes(ctx, db, folder, time.Now()); err != nil {
		t.Fatal(err)
	}
	assertShippedRecipe(t, ctx, db, "platform:clock@1", recipePublished)
	bad.Registry = "platform"
	bad.Version = "2"
	bad.Digest = bad.ContentDigest()
	folder["clock.json"].Data = recipeFile(t, bad)
	if err := LoadShippedRecipes(ctx, db, folder, time.Now()); err != nil {
		t.Fatal(err)
	}
	assertShippedRecipe(t, ctx, db, "platform:clock@1", recipePublished)
	assertShippedRecipe(t, ctx, db, "platform:clock@2", recipeDraft)
}

func recipeFile(t *testing.T, r thv1.Recipe) []byte {
	t.Helper()
	raw, err := json.Marshal(thv1.RecipeArtifact{Recipe: r})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func assertShippedRecipe(t *testing.T, ctx context.Context, db *sql.DB, ref, state string) {
	t.Helper()
	r, err := recipeRevisionByRef(ctx, db, ref)
	if err != nil || r.state != state || r.recipe.Digest != r.recipe.ContentDigest() {
		t.Fatalf("recipe %s expected %s: %+v, %v", ref, state, r, err)
	}
}
