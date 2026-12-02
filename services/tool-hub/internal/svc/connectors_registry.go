package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	regwire "github.com/letya999/h-hub/contracts/toolhub/registry"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/store"
)

func recipeDigest(recipe thv1.Recipe) string { return regwire.Digest(recipe) }

// SeedOperatorRecipes installs the bundled approved recipes in the catalog.
func SeedOperatorRecipes(ctx context.Context, db *sql.DB) error {
	recipes, err := regwire.ReadOperatorCatalog(platformFS)
	if err != nil {
		return fmt.Errorf("load operator recipe catalog: %w", err)
	}
	for _, recipe := range recipes {
		if err := putRecipe(ctx, db, recipe); err != nil {
			return err
		}
	}
	return nil
}

func putRecipe(ctx context.Context, db recipeWriter, r thv1.Recipe) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("recipe encode: %w", err)
	}
	result, err := db.ExecContext(ctx, `INSERT INTO recipe_catalog(registry,name,version,digest,recipe)
		VALUES($1,$2,$3,$4,$5) ON CONFLICT(registry,name,version) DO UPDATE
		SET digest=recipe_catalog.digest WHERE recipe_catalog.digest=excluded.digest`,
		r.Registry, r.Name, r.Version, r.Digest, raw)
	if err != nil {
		return fmt.Errorf("recipe import store: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("recipe import result: %w", err)
	}
	if count == 0 {
		return herrors.New(herrors.CodeConflict, "err.stale")
	}
	return nil
}

type recipeWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func loadRecipe(ctx context.Context, db *sql.DB, key string) (thv1.Recipe, error) {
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
	return thv1.DecodeRecipe(raw) //nolint:wrapcheck // the recipe codec labels invalid data
}

func installedRecipes(ctx context.Context, db *sql.DB) ([]thv1.Recipe, error) {
	rows, err := db.QueryContext(ctx, "SELECT recipe FROM recipe_catalog")
	if err != nil {
		return nil, fmt.Errorf("list installed recipes: %w", err)
	}
	return store.CollectRows(rows, nil, func(row store.RowScanner) (thv1.Recipe, error) { //nolint:wrapcheck // CollectRows supplies database context.
		var raw []byte
		if err := row.Scan(&raw); err != nil {
			return thv1.Recipe{}, err //nolint:wrapcheck // CollectRows wraps the scan error.
		}
		return thv1.DecodeRecipe(raw)
	})
}
