//go:build hhubdb

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

func createPassportSource(t *testing.T) registryDB {
	t.Helper()
	source := createEmptyRegistryDB(t)
	schema := os.DirFS(filepath.Join("..", "..", "services", "spawn-controller", "internal", "svc"))
	if err := fsm.EnsureSchema(t.Context(), source.pool, "fsm"); err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateThrough(t.Context(), source.pool, schema, "migrations", 5); err != nil {
		t.Fatal(err)
	}
	execRegistry(t, source.pool, `INSERT INTO spaces(id,owner,name,template,spec,digest)
		VALUES ('old-space','alice','old','default','{"workspace":{"skills":{"archived-skill":"archived instructions"}}}','old')`)
	return source
}

func TestPassportOnlySkillSeedsReachNewRegistry(t *testing.T) {
	t.Parallel()
	source, target := createPassportSource(t), createRegistryDB(t, "tool-hub")
	schema := os.DirFS(filepath.Join("..", "..", "services", "spawn-controller", "internal", "svc"))
	if err := materializeSource(t.Context(), source.pool, schema); err != nil {
		t.Fatal(err)
	}
	if _, err := transfer(t.Context(), source, target, cutoverMode); err != nil {
		t.Fatal(err)
	}
	assertRegistryValue(t, target.pool, `SELECT sources->>'archived-skill' FROM skill_imports WHERE space='old-space'`, "archived instructions")
}
