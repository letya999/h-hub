package svc

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"time"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

func putRecipe(ctx context.Context, db recipeWriter, r *thv1.Recipe) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("recipe encode: %w", err)
	}
	err = db.QueryRowContext(ctx, `INSERT INTO recipe_catalog(registry,name,version,digest,recipe)
		VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING RETURNING digest`,
		r.Registry, r.Name, r.Version, r.Digest, raw).Scan(&r.Digest)
	if !errors.Is(err, sql.ErrNoRows) {
		if err == nil {
			return nil
		}
		return fmt.Errorf("recipe import store: %w", err)
	}
	current, err := loadRecipe(ctx, db, r.Ref())
	if err != nil {
		return err
	}
	if current.ContentDigest() != r.ContentDigest() {
		return herrors.New(herrors.CodeConflict, "err.stale")
	}
	r.Digest = current.Digest
	_, err = db.ExecContext(ctx, `UPDATE recipe_catalog SET recipe=jsonb_set($1::jsonb,'{digest}',to_jsonb(digest))
		WHERE registry=$2 AND name=$3 AND version=$4 AND digest=$5`, raw, r.Registry, r.Name, r.Version, r.Digest)
	if err != nil {
		return fmt.Errorf("upgrade recipe serialization: %w", err)
	}
	return nil
}

type recipeWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func loadRecipe(ctx context.Context, db recipeWriter, key string) (thv1.Recipe, error) {
	ref, err := thv1.ParseRecipeRef(key)
	if err != nil {
		return thv1.Recipe{}, fmt.Errorf("read reviewed recipe reference: %w", err)
	}
	var raw []byte
	err = db.QueryRowContext(ctx, `SELECT recipe FROM recipe_catalog WHERE registry=$1 AND name=$2 AND version=$3`,
		ref.Registry, ref.Name, ref.Version).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return thv1.Recipe{}, herrors.New(herrors.CodeNotFound, "err.not-found").With("kind", "recipe") //nolint:wrapcheck // shared error form
	}
	if err != nil {
		return thv1.Recipe{}, fmt.Errorf("read recipe: %w", err)
	}
	return decodeCatalogRecipe(raw)
}

func decodeCatalogRecipe(raw []byte) (thv1.Recipe, error) {
	r, err := thv1.DecodeRecipe(raw)
	if err != nil {
		return r, fmt.Errorf("decode catalog recipe: %w", err)
	}
	return r, nil
}

func catalogRecipes(ctx context.Context, db *sql.DB, state string) ([]thv1.Recipe, error) {
	rows, err := db.QueryContext(ctx, `SELECT recipe `+recipeCatalogJoin+`
		WHERE m.state=$1 AND NOT (recipe ?| ARRAY['access','oauth'])
		AND NOT jsonb_path_exists(recipe, '$.requirements[*].auth[*].http ? (!exists(@.destination) || !exists(@.application))')`, state)
	if err != nil {
		return nil, fmt.Errorf("list installed recipes: %w", err)
	}
	return store.CollectRows(rows, nil, func(row store.RowScanner) (thv1.Recipe, error) { //nolint:wrapcheck // CollectRows supplies database context.
		var raw []byte
		if err := row.Scan(&raw); err != nil {
			return thv1.Recipe{}, err //nolint:wrapcheck // CollectRows wraps the scan error.
		}
		return decodeCatalogRecipe(raw)
	})
}

func installedRecipes(ctx context.Context, db *sql.DB) ([]thv1.Recipe, error) {
	return catalogRecipes(ctx, db, recipePublished)
}

type recipeRevision struct {
	recipe                                    thv1.Recipe
	state, source, sourceRevision, supersedes string
	differences                               []string
}

func (r recipeRevision) matchesDraft(digest string) bool {
	return r.state == recipePublished || r.state == recipeDraft && r.recipe.Digest == digest
}

const recipeCatalogJoin = `FROM recipe_catalog r JOIN fsm.machines m ON m.kind='connector-recipe' AND m.id=r.recipe_ref `
const recipeRevisionSelect = `SELECT r.recipe,m.state,r.source_key,r.source_revision,COALESCE(r.supersedes,''),r.differences ` + recipeCatalogJoin

func readRecipeRevision(row store.RowScanner) (recipeRevision, error) {
	var r recipeRevision
	var raw, diff []byte
	err := row.Scan(&raw, &r.state, &r.source, &r.sourceRevision, &r.supersedes, &diff)
	if errors.Is(err, sql.ErrNoRows) {
		return r, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if err != nil {
		return r, fmt.Errorf("read recipe revision: %w", err)
	}
	r.recipe, err = thv1.DecodeRecipe(raw)
	if err != nil {
		return r, fmt.Errorf("read recipe content: %w", err)
	}
	if err := json.Unmarshal(diff, &r.differences); err != nil {
		return r, fmt.Errorf("read recipe differences: %w", err)
	}
	return r, nil
}

func recipeRevisionByRef(ctx context.Context, db recipeWriter, key string) (recipeRevision, error) {
	if _, err := thv1.ParseRecipeRef(key); err != nil {
		return recipeRevision{}, fmt.Errorf("read recipe reference: %w", err)
	}
	return readRecipeRevision(db.QueryRowContext(ctx, recipeRevisionSelect+"WHERE r.recipe_ref=$1", key))
}

func publishedRecipe(ctx context.Context, db recipeWriter, source string) (recipeRevision, error) {
	r, err := readRecipeRevision(db.QueryRowContext(ctx, recipeRevisionSelect+"WHERE r.source_key=$1 AND m.state='published' ORDER BY r.reviewed_at DESC, r.version DESC LIMIT 1", source))
	if thv1.RecipeNeedsReview(err) {
		return recipeRevision{}, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	return r, err
}

func lockRecipeSource(ctx context.Context, tx *sql.Tx, source string) error {
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,2))", source); err != nil {
		return fmt.Errorf("serialize recipe source: %w", err)
	}
	return nil
}

type recipeDraftInput struct {
	recipe   thv1.Recipe
	now      time.Time
	source   string
	revision bool
	catalog  bool
}

func recordRecipeDraft(ctx context.Context, tx *sql.Tx, in recipeDraftInput) (recipeRevision, error) {
	r := in.recipe
	source, err := recipeSource(ctx, tx, in)
	if err != nil {
		return recipeRevision{}, err
	}
	content := r.ContentDigest()
	if err := lockRecipeSource(ctx, tx, source); err != nil {
		return recipeRevision{}, err
	}
	base, err := publishedRecipe(ctx, tx, source)
	if err != nil && herrors.CodeOf(err) != herrors.CodeNotFound {
		return base, err
	}
	if in.catalog && catalogMatchesRevision(base, r, content) {
		return base, nil
	}
	current, err := findRecipeDraft(ctx, tx, &r, draftIdentity{content: content, base: recipeBaseRef(base), revised: in.revision})
	if herrors.CodeOf(err) != herrors.CodeNotFound {
		return current, err
	}
	r.Digest = r.ContentDigest()
	draft := recipeRevision{recipe: r, state: recipeDraft, source: source, sourceRevision: content}
	if base.state != "" {
		draft.supersedes, draft.differences = base.recipe.Ref(), thv1.RecipeDifferences(base.recipe, r)
	}
	return draft, insertRecipeDraft(ctx, tx, &draft, in.now)
}

func recipeSource(ctx context.Context, tx *sql.Tx, in recipeDraftInput) (string, error) {
	if in.source != "" {
		return in.source, nil
	}
	r := in.recipe
	source := r.Registry + ":" + r.Name
	if r.Registry != "platform" {
		return source, nil
	}
	err := tx.QueryRowContext(ctx, `SELECT source_key FROM recipe_catalog
		WHERE registry='platform' AND name=$1 ORDER BY created_at,version LIMIT 1`, r.Name).Scan(&source)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("read shipped recipe source: %w", err)
	}
	return source, nil
}

func catalogMatchesRevision(base recipeRevision, r thv1.Recipe, content string) bool {
	if base.state != recipePublished {
		return false
	}
	return base.sourceRevision == content || base.sourceRevision == "" && base.recipe.Ref() == r.Ref() && thv1.MatchesCatalogLaunch(base.recipe, r)
}

type draftIdentity struct {
	content, base string
	revised       bool
}

func findRecipeDraft(ctx context.Context, tx *sql.Tx, r *thv1.Recipe, identity draftIdentity) (recipeRevision, error) {
	current, err := recipeRevisionByRef(ctx, tx, r.Ref())
	if err != nil {
		return current, err
	}
	if (current.sourceRevision == identity.content || current.recipe.ContentDigest() == identity.content) &&
		(current.state != recipeDraft || current.supersedes == identity.base) {
		return current, nil
	}
	if !identity.revised {
		return current, herrors.New(herrors.CodeConflict, "err.stale")
	}
	suffix := sha256.Sum256([]byte(identity.content + identity.base))
	r.Version = r.Version[:min(len(r.Version), 148)] + fmt.Sprintf("+revision.%x", suffix[:8])
	current, err = recipeRevisionByRef(ctx, tx, r.Ref())
	if err == nil && current.sourceRevision != identity.content {
		return current, herrors.ErrStale
	}
	return current, err
}

func insertRecipeDraft(ctx context.Context, tx *sql.Tx, draft *recipeRevision, now time.Time) error {
	r := &draft.recipe
	if err := putRecipe(ctx, tx, r); err != nil {
		return err
	}
	diff, err := json.Marshal(draft.differences)
	if err != nil {
		return fmt.Errorf("encode recipe differences: %w", err)
	}
	provenance := r.Source
	if provenance == "" {
		provenance = r.Ref()
	}
	if _, err := tx.ExecContext(ctx, `UPDATE recipe_catalog SET source_key=$2, provenance=$3, source_revision=$4,
	supersedes=NULLIF($5,''), differences=$6 WHERE recipe_ref=$1`,
		r.Ref(), draft.source, provenance, draft.sourceRevision, draft.supersedes, diff); err != nil {
		return fmt.Errorf("record recipe provenance: %w", err)
	}
	if err := recipeMachine.Create(ctx, tx, hubClock{func() time.Time { return now }},
		fsm.CreateReq{ID: r.Ref(), Initial: recipeDraft, Actor: "tool-hub"}); err != nil {
		return fmt.Errorf("open recipe draft: %w", err)
	}
	return nil
}

type recipePublication struct {
	recipe                thv1.Recipe
	draftDigest, reviewer string
	grants                []string
	now                   time.Time
}

func publishRecipe(ctx context.Context, tx *sql.Tx, p recipePublication) error {
	if p.reviewer == "" || !slices.Contains(p.grants, "connectors.review") {
		return herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return transitionRecipePublication(ctx, tx, p)
}

func transitionRecipePublication(ctx context.Context, tx *sql.Tx, p recipePublication) error {
	draft, err := recipeRevisionByRef(ctx, tx, p.recipe.Ref())
	if err != nil {
		return err
	}
	if err := lockRecipeSource(ctx, tx, draft.source); err != nil {
		return err
	}
	draft, err = recipeRevisionByRef(ctx, tx, p.recipe.Ref())
	if err != nil {
		return err
	}
	if draft.state == recipePublished && draft.recipe.Digest == p.recipe.Digest {
		return nil
	}
	if draft.state != recipeDraft || draft.recipe.Digest != p.draftDigest || len(p.recipe.Inventory.Tools) == 0 {
		return herrors.ErrStale
	}
	if err := supersedeRecipeSource(ctx, tx, draft, p); err != nil {
		return err
	}
	return stepRecipe(ctx, tx, fsm.Request{ID: p.recipe.Ref(), Event: "publish", Actor: p.reviewer, At: p.now}, &p.recipe)
}

func recipeBaseRef(base recipeRevision) string {
	if base.state == recipePublished {
		return base.recipe.Ref()
	}
	return ""
}

func supersedeRecipeSource(ctx context.Context, tx *sql.Tx, draft recipeRevision, p recipePublication) error {
	base, err := publishedRecipe(ctx, tx, draft.source)
	if err != nil && herrors.CodeOf(err) != herrors.CodeNotFound {
		return err
	}
	if recipeBaseRef(base) != draft.supersedes {
		return herrors.ErrStale
	}
	rows, err := tx.QueryContext(ctx, `SELECT recipe_ref `+recipeCatalogJoin+`
		WHERE r.source_key=$1 AND m.state='published' ORDER BY r.version`, draft.source)
	if err != nil {
		return fmt.Errorf("read recipes to supersede: %w", err)
	}
	refs, err := store.CollectRows(rows, nil, func(row store.RowScanner) (string, error) {
		var ref string
		err := row.Scan(&ref)
		return ref, err //nolint:wrapcheck // CollectRows supplies database context
	})
	if err != nil {
		return fmt.Errorf("list recipes to supersede: %w", err)
	}
	for _, ref := range refs {
		if err := stepRecipe(ctx, tx, fsm.Request{ID: ref, Event: "replace", Actor: p.reviewer, At: p.now}, nil); err != nil {
			return err
		}
	}
	return nil
}

func retireRecipe(ctx context.Context, tx *sql.Tx, key, actor string, now time.Time) error {
	r, err := recipeRevisionByRef(ctx, tx, key)
	if err != nil {
		return err
	}
	if err := lockRecipeSource(ctx, tx, r.source); err != nil {
		return err
	}
	current, err := recipeRevisionByRef(ctx, tx, key)
	if err != nil || current.state == "retired" {
		return err
	}
	return recipeMachine.Transition(ctx, tx, fsm.Request{ID: key, Event: "retire", Actor: actor, At: now}, nil) //nolint:wrapcheck // preserve FSM refusal
}

func stepRecipe(ctx context.Context, tx *sql.Tx, req fsm.Request, published *thv1.Recipe) error {
	if published == nil {
		return recipeMachine.Transition(ctx, tx, req, nil) //nolint:wrapcheck // preserve FSM refusal
	}
	return recipeMachine.Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, change fsm.Change) error { //nolint:wrapcheck // preserve FSM refusal
		raw, err := json.Marshal(published)
		if err != nil {
			return fmt.Errorf("encode published recipe: %w", err)
		}
		_, err = tx.ExecContext(ctx, `UPDATE recipe_catalog SET reviewed_by=$2, reviewed_at=$3, recipe=$4, digest=$5
			WHERE recipe_ref=$1`, change.ID, req.Actor, req.At, raw, published.Digest)
		if err != nil {
			return fmt.Errorf("record reviewed recipe: %w", err)
		}
		return nil
	})
}

func requirePublishedRecipe(ctx context.Context, tx *sql.Tx, key string) error {
	var state string
	err := tx.QueryRowContext(ctx, "SELECT m.state "+recipeCatalogJoin+"WHERE r.recipe_ref=$1 FOR SHARE OF m", key).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) || err == nil && state != recipePublished {
		return herrors.ErrStale
	}
	if err != nil {
		return fmt.Errorf("check recipe admission: %w", err)
	}
	return nil
}

func recordShippedRecipes(ctx context.Context, tx *sql.Tx, recipes []thv1.Recipe, now time.Time) error {
	for _, recipe := range recipes {
		if err := recordShippedRecipe(ctx, tx, recipe, now); err != nil {
			return err
		}
	}
	return nil
}

func recordShippedRecipe(ctx context.Context, tx *sql.Tx, recipe thv1.Recipe, now time.Time) error {
	source := ""
	if recipe.Registry != "platform" {
		source = recipe.Registry + ":" + recipe.Name
	}
	if recipe.Source == "" {
		recipe.Source = recipe.Ref()
	}
	recipe.Registry = "platform"
	if !recipe.Compatible() {
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	r, err := recordRecipeDraft(ctx, tx, recipeDraftInput{recipe: recipe, now: now, source: source, revision: true})
	if err != nil || r.state != recipeDraft || r.supersedes != "" {
		return err
	}
	var prior bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM recipe_catalog WHERE source_key=$1 AND reviewed_at IS NOT NULL)`,
		r.source).Scan(&prior); err != nil {
		return fmt.Errorf("check previous release review: %w", err)
	}
	if prior {
		return nil
	}
	return stepRecipe(ctx, tx, fsm.Request{ID: r.recipe.Ref(), Event: "publish", Actor: "release-review", At: now}, &r.recipe)
}

// LoadShippedRecipes validates the folder before recording any release artifact.
func LoadShippedRecipes(ctx context.Context, db *sql.DB, folder fs.FS, now time.Time) error {
	recipes, err := thv1.ReadRecipeFolder(folder)
	if err != nil {
		return fmt.Errorf("read release artifacts: %w", err)
	}
	if len(recipes) == 0 {
		return nil
	}
	return store.ExecTransaction(ctx, db, func(tx *sql.Tx) error { //nolint:wrapcheck // preserve artifact refusal
		return recordShippedRecipes(ctx, tx, recipes, now)
	})
}
