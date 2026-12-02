//go:build hhubdb

package svc

import (
	"context"
	"crypto/rand"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

func TestSkillFilesPrecedeSelectionAndAnUncommittedEditKeepsTheOldView(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	space := skillSpace{id: "isolated", volume: t.TempDir()}
	s := &Server{db: db, deps: Deps{SkillProjectionsDir: space.volume}}
	old := skillFilesNote(t, "previous text")
	next := skillFilesNote(t, "candidate text")
	if _, err := db.ExecContext(ctx, "INSERT INTO skill_imports VALUES ($1,'null')", space.id); err != nil {
		t.Fatal(err)
	}
	if err := withRegistryMutation(s, ctx, space.id, func(tx *sql.Tx) error {
		return publishStoredSkill(ctx, tx, space, old)
	}); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by explicit rollback
	if err := publishStoredSkill(ctx, tx, space, next); err != nil {
		t.Fatal(err)
	}
	assertSkillFile(t, space, next, filepath.Join(thv1.SkillRevisionDirectory, next.entry.Revision, thv1.SkillFile))
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	checkStoredView(t, s, ctx, space, old)
}

func checkStoredView(t *testing.T, s *Server, ctx context.Context, space skillSpace, old storedSkill) {
	t.Helper()
	item, err := effectiveSkill(ctx, s.db, space, old.entry.Name)
	if err != nil || item.entry.Revision != old.entry.Revision {
		t.Fatalf("revision changed after rollback: %s, %v", item.entry.Revision, err)
	}
	view := assertSkillFile(t, space, old, filepath.Join("skills", old.entry.Name, thv1.SkillFile))
	source := assertSkillFile(t, space, old, filepath.Join(thv1.SkillRevisionDirectory, old.entry.Revision, thv1.SkillFile))
	if !os.SameFile(view, source) {
		t.Fatal("runtime view has a second physical copy of the skill")
	}
}

func assertSkillFile(t *testing.T, space skillSpace, item storedSkill, rel string) os.FileInfo {
	t.Helper()
	file := filepath.Join(space.volume, sv1.WorkspaceSubtree, space.id, rel)
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	var expected []byte
	for key, contents := range item.tree {
		if strings.HasSuffix(filepath.ToSlash(rel), "/"+key) {
			expected = contents
			break
		}
	}
	if err != nil || expected == nil || string(data) != string(expected) {
		t.Fatalf("stored skill file differs at %s: %v", rel, err)
	}
	return info
}

func skillFilesNote(t *testing.T, body string) storedSkill {
	t.Helper()
	item, err := newStoredSkill("notes", "own", skillTree{
		thv1.SkillFile:    []byte("---\nname: notes\ndescription: A file-backed skill\n---\n" + body + "\n"),
		"nested/data.bin": {0, 255, 100},
	})
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func TestSkillFileTransferAndRestoreCheckInactiveRevisions(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	space := skillSpace{id: "restore-" + strings.ToLower(rand.Text()), volume: t.TempDir()}
	old, current := skillFilesNote(t, "old"), skillFilesNote(t, "current")
	obsolete, err := newStoredSkill("hhub-connectors", "platform", skillTree{
		thv1.SkillFile: []byte("---\nname: hhub-connectors\ndescription: Older onboarding guidance\n---\nOld release\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	seedPreFileRegistry(t, db, space.id, current, old, obsolete)
	refuseIncompleteFirstTransfer(t, db, space, old.entry.Revision)
	for range 2 {
		count, err := TransferSkillRevisions(ctx, db, space.volume, false)
		if err != nil || count != 3 {
			t.Fatalf("transfer checked %d revisions: %v", count, err)
		}
	}
	checkMigratedSkillRecords(t, db, space, current.entry.Revision)
	assertSkillFile(t, space, obsolete, filepath.Join(thv1.SkillRevisionDirectory, obsolete.entry.Revision, thv1.SkillFile))
	assertSkillFile(t, space, old, filepath.Join(thv1.SkillRevisionDirectory, old.entry.Revision, "nested/data.bin"))
	verifyRestoredRevisions(t, db, space, old, current)
}

func refuseIncompleteFirstTransfer(t *testing.T, db *sql.DB, space skillSpace, revision string) {
	t.Helper()
	incomplete := filepath.Join(space.volume, sv1.WorkspaceSubtree, space.id, thv1.SkillRevisionDirectory, revision)
	if err := os.MkdirAll(incomplete, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := TransferSkillRevisions(t.Context(), db, space.volume, false); err == nil {
		t.Fatal("transfer replaced an existing incomplete revision")
	}
	var marked int
	if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM skill_revisions WHERE file_digest IS NOT NULL").Scan(&marked); err != nil || marked != 0 {
		t.Fatalf("failed transfer marked %d revisions: %v", marked, err)
	}
	if err := os.Remove(incomplete); err != nil {
		t.Fatal(err)
	}
}

func verifyRestoredRevisions(t *testing.T, db *sql.DB, space skillSpace, old, current storedSkill) {
	t.Helper()
	ctx := t.Context()
	s := &Server{db: db, deps: Deps{SkillProjectionsDir: space.volume}}
	req := thv1.SkillResourceReq{SkillInventoryReq: thv1.SkillInventoryReq{Space: space.id},
		SkillResource: thv1.SkillResource{Name: old.entry.Name, Revision: old.entry.Revision}}
	result, err := loadSkillResource(ctx, s, req)
	if err != nil || string(result.Data) != string(old.tree[thv1.SkillFile]) {
		t.Fatalf("read inactive revision: %v", err)
	}
	active, err := effectiveSkill(ctx, db, space, old.entry.Name)
	if err != nil || active.entry.Revision != current.entry.Revision {
		t.Fatalf("active revision not preserved: %s, %v", active.entry.Revision, err)
	}
	inactive := filepath.Join(space.volume, sv1.WorkspaceSubtree, space.id,
		thv1.SkillRevisionDirectory, old.entry.Revision, thv1.SkillFile)
	if err := os.Remove(inactive); err != nil {
		t.Fatal(err)
	}
	if _, err := TransferSkillRevisions(ctx, db, space.volume, true); err == nil {
		t.Fatal("new restore accepted a missing inactive file")
	}
	if err := os.WriteFile(inactive, []byte("different"), 0o444); err != nil {
		t.Fatal(err)
	}
	if _, err := TransferSkillRevisions(ctx, db, space.volume, false); err == nil {
		t.Fatal("repeat transfer accepted corrupt verified files")
	}
}

func seedPreFileRegistry(t *testing.T, db *sql.DB, space string, current storedSkill, older ...storedSkill) {
	t.Helper()
	ctx := t.Context()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	for _, item := range append(older, current) {
		if err := insertSkillMetadata(ctx, tx, space, item); err != nil {
			t.Fatal(err)
		}
		if err := selectSkillRevision(ctx, tx, space, item.entry); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE skill_revisions SET file_digest=NULL WHERE space=$1", space); err != nil {
		t.Fatal(err)
	}
	if err := saveSkillReceipt(ctx, tx, space, "retained", skillReceipt{
		digest: "test-operation", out: thv1.SkillChangeResp{Applied: true, Revision: current.entry.Revision},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO skill_imports(space,sources) VALUES ($1,'null')`, space); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func checkMigratedSkillRecords(t *testing.T, db *sql.DB, space skillSpace, revision string) {
	t.Helper()
	ctx := t.Context()
	t.Cleanup(func() {
		if _, err := db.ExecContext(context.Background(), `DELETE FROM fsm.outbox WHERE machine_id=$1`, space.id); err != nil {
			t.Error(err)
		}
	})
	if _, err := db.ExecContext(ctx, `INSERT INTO fsm.outbox(kind,machine_id,topic,payload)
		VALUES ('space',$1,'project-skill','{}'),('owner_request',$1,'deliver-request','{}')`, space.id); err != nil {
		t.Fatal(err)
	}
	if err := RestoreSkillViews(ctx, db, space.volume); err != nil {
		t.Fatal(err)
	}
	assertCurrentConnectorSkill(t, db, space)
	var pending, completed bool
	if err := db.QueryRowContext(ctx, `SELECT bool_and(done_at IS NULL) FILTER (WHERE topic='deliver-request'),
		bool_and(done_at IS NOT NULL) FILTER (WHERE topic='project-skill') FROM fsm.outbox WHERE machine_id=$1`,
		space.id).Scan(&pending, &completed); err != nil || !pending || !completed {
		t.Fatalf("restore changed unrelated effects: pending=%t completed=%t (%v)", pending, completed, err)
	}
	assertRetainedSkillReceipt(t, db, space.id, revision)
}

func assertCurrentConnectorSkill(t *testing.T, db *sql.DB, space skillSpace) {
	t.Helper()
	item, err := effectiveSkill(t.Context(), db, space, "hhub-connectors")
	if err != nil || item.entry.Origin != "platform" {
		t.Fatalf("migrated space onboarding skill: origin=%q, err=%v", item.entry.Origin, err)
	}
	doc, err := platformFS.ReadFile("platform/skills/hhub-connectors/" + thv1.SkillFile)
	if err != nil || string(item.tree[thv1.SkillFile]) != string(doc) {
		t.Fatalf("existing space did not receive the current onboarding skill: %v", err)
	}
}

func assertRetainedSkillReceipt(t *testing.T, db *sql.DB, space, revision string) {
	t.Helper()
	ctx := t.Context()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // read-only test transaction
	receipt, found, err := readSkillReceipt(ctx, tx, space, "retained")
	if err != nil || !found || receipt.digest != "test-operation" || !receipt.out.Applied || receipt.out.Revision != revision {
		t.Fatalf("transfer changed operation receipt: %+v (%v)", receipt, err)
	}
}
