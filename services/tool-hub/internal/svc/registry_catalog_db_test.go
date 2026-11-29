//go:build hhubdb

package svc

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestSkillSearchCoversLargeCatalogAndRejectsStalePage(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	space := seedSkillCatalog(t, ctx, db)
	page, err := querySkillInventory(ctx, db, thv1.SkillInventoryReq{Space: space, Limit: 10})
	if err != nil || page.Total != 250 || page.NextOffset != 10 || len(page.Packages) != 10 {
		t.Fatalf("catalog page = %+v, %v", page, err)
	}
	found, err := querySkillInventory(ctx, db, thv1.SkillInventoryReq{Space: space, Query: "ежемесячный итог"})
	if err != nil || found.Total != 1 || found.Packages[0].Name != "package-249" {
		t.Fatalf("body search = %+v, %v", found, err)
	}
	hideCatalogItem(t, ctx, db, space)
	if _, err := querySkillInventory(ctx, db, thv1.SkillInventoryReq{Space: space, Offset: 10, CatalogRevision: page.CatalogRevision}); herrors.CodeOf(err) != herrors.CodeStale {
		t.Fatalf("stale page = %v", err)
	}
	hidden, err := querySkillInventory(ctx, db, thv1.SkillInventoryReq{Space: space, Query: "ежемесячный итог"})
	if err != nil || hidden.Total != 0 {
		t.Fatalf("hidden search item = %+v, %v", hidden, err)
	}
}

func seedSkillCatalog(t *testing.T, ctx context.Context, db *sql.DB) string {
	t.Helper()
	space := "catalog-" + rand.Text()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	for i := range 250 {
		name := fmt.Sprintf("package-%03d", i)
		hint := "Workflow body"
		if i == 249 {
			hint = "Сформируй ежемесячный итог."
		}
		doc := fmt.Sprintf("---\nname: %s\ndescription: Package %03d\n---\n%s\n", name, i, hint)
		item, err := newStoredSkill(name, "own", skillTree{thv1.SkillFile: []byte(doc)})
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
	if err := insertSkillMetadata(ctx, tx, space, item); err != nil {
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
	ctx, db := toolDB(t)
	storage := t.TempDir()
	s := &Server{db: db, deps: Deps{SkillProjectionsDir: storage}}
	space := "seed-" + rand.Text()
	dir := filepath.Join(storage, sv1.WorkspaceSubtree, space, "skills")
	seedSkillImport(t, ctx, db, space, dir)
	if err := ensureRegistrySpace(s, ctx, space); err != nil {
		t.Fatal(err)
	}
	// Rehearse a backup made before the release stored file digests.
	if _, err := db.ExecContext(ctx, "UPDATE skill_revisions SET file_digest=NULL WHERE space=$1", space); err != nil {
		t.Fatal(err)
	}
	s.deps.SkillProjectionsDir = t.TempDir()
	if _, err := TransferSkillRevisions(ctx, db, s.deps.SkillProjectionsDir, false); err != nil {
		t.Fatal(err)
	}
	if err := ensureRegistrySpace(s, ctx, space); err != nil {
		t.Fatal(err)
	}
	for name, original := range map[string]string{
		"from-layer":    "# Existing layer text",
		"from-files":    "# Existing workspace text",
		"hhub-platform": "# h-hub workspace",
	} {
		item, err := effectiveSkill(ctx, db, skillSpace{id: space, volume: s.deps.SkillProjectionsDir}, name)
		if err != nil || !strings.Contains(string(item.tree[thv1.SkillFile]), original) {
			t.Fatalf("import %s: %v", name, err)
		}
		published := filepath.Join(s.deps.SkillProjectionsDir, sv1.WorkspaceSubtree, space, "skills", name, thv1.SkillFile)
		raw, err := os.ReadFile(published)
		if err != nil || string(raw) != string(item.tree[thv1.SkillFile]) {
			t.Fatalf("restored projection %s: %v", name, err)
		}
	}
}

func seedSkillImport(t *testing.T, ctx context.Context, db *sql.DB, space, dir string) {
	t.Helper()
	if _, err := db.ExecContext(ctx, `INSERT INTO skill_imports(space,sources)
		VALUES($1,'{"from-layer":"# Existing layer text"}')`, space); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.ExecContext(context.Background(), `DELETE FROM fsm.outbox WHERE kind='space' AND machine_id=$1`, space); err != nil {
			t.Error(err)
		}
	})
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "from-files.md"), []byte("# Existing workspace text"), 0o644); err != nil {
		t.Fatal(err)
	}
}
