//go:build hhubdb

package svc

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestSkillSearchCoversLargeCatalogAndRejectsStalePage(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	_, db, _ := ensureSvc(t, ctx)
	space := seedSkillCatalog(t, ctx, db)
	page, err := querySkillInventory(ctx, db, sv1.SkillInventoryReq{Space: space, Limit: 10})
	if err != nil || page.Total != 250 || page.NextOffset != 10 || len(page.Packages) != 10 {
		t.Fatalf("catalog page = %+v, %v", page, err)
	}
	found, err := querySkillInventory(ctx, db, sv1.SkillInventoryReq{Space: space, Query: "ежемесячный итог"})
	if err != nil || found.Total != 1 || found.Packages[0].Name != "package-249" {
		t.Fatalf("body search = %+v, %v", found, err)
	}
	hideCatalogItem(t, ctx, db, space)
	if _, err := querySkillInventory(ctx, db, sv1.SkillInventoryReq{Space: space, Offset: 10, CatalogRevision: page.CatalogRevision}); herrors.CodeOf(err) != herrors.CodeStale {
		t.Fatalf("stale page = %v", err)
	}
	hidden, err := querySkillInventory(ctx, db, sv1.SkillInventoryReq{Space: space, Query: "ежемесячный итог"})
	if err != nil || hidden.Total != 0 {
		t.Fatalf("hidden search item = %+v, %v", hidden, err)
	}
}

func seedSkillCatalog(t *testing.T, ctx context.Context, db *sql.DB) string {
	t.Helper()
	space := newID("space")
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	if _, err := tx.ExecContext(ctx, `INSERT INTO spaces(id,owner,name,template,spec,digest)
        VALUES ($1,'catalog-owner','search','assistant','{}','fixture')`, space); err != nil {
		t.Fatal(err)
	}
	for i := range 250 {
		name := fmt.Sprintf("package-%03d", i)
		hint := "Workflow body"
		if i == 249 {
			hint = "Сформируй ежемесячный итог."
		}
		doc := fmt.Sprintf("---\nname: %s\ndescription: Package %03d\n---\n%s\n", name, i, hint)
		item, err := newStoredSkill(name, "own", skillTree{sv1.SkillFile: []byte(doc)})
		if err != nil {
			t.Fatal(err)
		}
		seedSelectedSkill(t, ctx, tx, space, item)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return space
}

func seedSelectedSkill(t *testing.T, ctx context.Context, tx *sql.Tx, space string, item storedSkill) {
	t.Helper()
	if err := saveSkillRevision(ctx, tx, space, item); err != nil {
		t.Fatal(err)
	}
	if err := selectSkillRevision(ctx, tx, space, item.entry); err != nil {
		t.Fatal(err)
	}
}

func hideCatalogItem(t *testing.T, ctx context.Context, db *sql.DB, space string) {
	t.Helper()
	if _, err := db.ExecContext(ctx, `INSERT INTO skill_choices(space,name,origin) VALUES($1,'package-249','')`, space); err != nil {
		t.Fatal(err)
	}
}

func TestSkillImportPreservesLayerAndWorkspaceDocuments(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	fixture, db, _ := ensureSvc(t, ctx)
	space := skillSpace{id: newID("space"), dir: t.TempDir()}
	seedSkillImport(t, ctx, db, space)
	if err := ensureSkillStore(fixture.s, ctx, space); err != nil {
		t.Fatal(err)
	}
	for name, original := range map[string]string{
		"from-layer":    "# Existing layer text",
		"from-files":    "# Existing workspace text",
		"hhub-platform": "# h-hub workspace",
	} {
		item, err := effectiveSkill(ctx, db, space.id, name)
		if err != nil || !strings.Contains(string(item.tree[sv1.SkillFile]), original) {
			t.Fatalf("import %s: %v", name, err)
		}
	}
}

func seedSkillImport(t *testing.T, ctx context.Context, db *sql.DB, space skillSpace) {
	t.Helper()
	if _, err := db.ExecContext(ctx, `INSERT INTO spaces(id,owner,name,template,spec,digest)
		VALUES($1,'existing-owner','old-space','assistant','{}','fixture')`, space.id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO skill_imports(space,sources)
		VALUES($1,'{"from-layer":"# Existing layer text"}')`, space.id); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(space.dir, "skills")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "from-files.md"), []byte("# Existing workspace text"), 0o644); err != nil {
		t.Fatal(err)
	}
}
