//go:build hhubdb

package svc

import (
	"context"
	"crypto/rand"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/log"
)

func TestSkillPublicationConsumesOnlyRegistryEffects(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	now := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	s := &Server{db: db, deps: Deps{SkillProjectionsDir: dir, Now: func() time.Time { return now }}}
	space := "effect-" + rand.Text()
	item, err := newStoredSkill("notes", "own", skillTree{thv1.SkillFile: []byte(sampleSkill)})
	if err != nil {
		t.Fatal(err)
	}
	seedSkillEffects(t, db, space, now, item)
	registryPublicationPass(s, ctx, log.New("tool-hub", io.Discard))
	published := filepath.Join(dir, sv1.WorkspaceSubtree, space, "skills", "notes", skillRevisionFile)
	raw, err := os.ReadFile(published)
	if err != nil || string(raw) != item.entry.Revision {
		t.Fatalf("published revision = %q, %v", raw, err)
	}
	var publishedDone, approvalPending int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE kind='space' AND done_at IS NOT NULL),
	    count(*) FILTER (WHERE kind='owner_request' AND done_at IS NULL)
	    FROM fsm.outbox WHERE machine_id=$1`, space).Scan(&publishedDone, &approvalPending); err != nil {
		t.Fatal(err)
	}
	if publishedDone != 1 || approvalPending != 1 {
		t.Fatalf("completed publications = %d, pending approvals = %d", publishedDone, approvalPending)
	}
}

func seedSkillEffects(t *testing.T, db *sql.DB, space string, now time.Time, item storedSkill) {
	t.Helper()
	ctx := t.Context()
	t.Cleanup(func() {
		if _, err := db.ExecContext(context.Background(), `DELETE FROM fsm.outbox WHERE machine_id=$1`, space); err != nil {
			t.Error(err)
		}
	})
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	if _, err := tx.ExecContext(ctx, `INSERT INTO skill_imports(space,sources) VALUES($1,'null')`, space); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO fsm.outbox(kind,machine_id,topic,payload,due_at)
	    VALUES('owner_request',$1,'deliver-request','{}',$2)`, space, now); err != nil {
		t.Fatal(err)
	}
	if err := publishStoredSkill(ctx, tx, skillSpace{id: space}, item); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE fsm.outbox SET due_at=$2 WHERE machine_id=$1 AND kind='space'`, space, now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
