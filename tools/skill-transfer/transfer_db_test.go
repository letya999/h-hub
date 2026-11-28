//go:build hhubdb

package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
	"github.com/letya999/h-hub/shared/store/admin"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestTransferPreservesChoicesReceiptsAndOrderedPublications(t *testing.T) {
	t.Parallel()
	source, target := registryFixture(t)
	for range 2 {
		spaces, err := transfer(t.Context(), source, target)
		if err != nil || spaces != 2 {
			t.Fatalf("transfer: spaces=%d err=%v", spaces, err)
		}
	}
	assertRegistryValue(t, target.pool, `SELECT revision FROM visible_skill_revisions
		WHERE space='space-a' AND name='alpha'`, "r2")
	assertRegistryValue(t, target.pool, `SELECT response->>'revision' FROM skill_change_receipts
		WHERE space='space-a' AND key='call'`, "r2")
	assertRegistryValue(t, target.pool, `SELECT sources::text FROM skill_imports WHERE space='space-b'`, "null")
	assertRegistryValue(t, target.pool, `SELECT search::text FROM skill_revisions
		WHERE space='space-a' AND revision='r2'`, "'harness':1")
	assertRegistryValue(t, target.pool, `SELECT string_agg(machine_id || '/' || encode(payload,'hex'), ',' ORDER BY seq)
		FROM fsm.outbox`, "request/7a,space-a/000102,space-b/10,space-a/000102")
	assertRegistryValue(t, target.pool, `SELECT timezone('UTC',min(due_at))::date::text FROM fsm.outbox
		WHERE topic='project-skill'`, "2026-01-02")
	assertRegistryValue(t, source.pool, `SELECT count(*)::text FROM fsm.outbox
		WHERE topic='project-skill' AND done_at IS NOT NULL`, "1")

	execRegistry(t, target.pool, `UPDATE skill_choices SET origin='' WHERE space='space-a'`)
	if _, err := transfer(t.Context(), source, target); err == nil || !strings.Contains(err.Error(), "diverged") {
		t.Fatalf("post-cutover write should prevent transfer: %v", err)
	}
	assertRegistryValue(t, target.pool, `SELECT origin FROM skill_choices WHERE space='space-a'`, "")
}

func TestTransferRefusesConnectedWriterAndRollsBackPartialCopy(t *testing.T) {
	t.Parallel()
	source, target := registryFixture(t)
	peer := openRegistryDB(t, source.name)
	if _, err := transfer(t.Context(), source, target); err == nil || !strings.Contains(err.Error(), "clients stopped") {
		t.Fatalf("connected writer should prevent transfer: %v", err)
	}
	if err := peer.Close(); err != nil {
		t.Fatal(err)
	}
	execRegistry(t, target.pool, `ALTER TABLE skill_choices ADD CONSTRAINT refuse_seed CHECK (name <> 'alpha')`)
	if _, err := transfer(t.Context(), source, target); err == nil || !strings.Contains(err.Error(), "skill_choices") {
		t.Fatalf("target constraint should abort transfer: %v", err)
	}
	assertRegistryValue(t, target.pool, `SELECT count(*)::text FROM skill_revisions`, "0")
	assertRegistryValue(t, target.pool, `SELECT count(*)::text FROM skill_imports`, "0")
	assertRegistryValue(t, target.pool, `SELECT count(*)::text FROM fsm.outbox
		WHERE topic='project-skill'`, "0")
	assertRegistryValue(t, target.pool, `SELECT count(*)::text FROM fsm.outbox
		WHERE topic='deliver-request'`, "1")
}

func registryFixture(t *testing.T) (registryDB, registryDB) {
	t.Helper()
	source := createRegistryDB(t, "spawn-controller")
	target := createRegistryDB(t, "tool-hub")
	execRegistry(t, source.pool, sourceRows)
	execRegistry(t, target.pool, `INSERT INTO fsm.outbox(kind,machine_id,topic,payload)
		VALUES ('owner_request','request','deliver-request',decode('7a','hex'))`)
	return source, target
}

func createRegistryDB(t *testing.T, svc string) registryDB {
	t.Helper()
	ctx := t.Context()
	parent, err := store.Connect(ctx, testkit.DSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeRegistry(t, parent) })
	var owner string
	if err := parent.QueryRowContext(ctx, "SELECT current_user").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	name := "skill_transfer_test_" + strings.ToLower(rand.Text())
	if err := admin.EnsureDatabase(ctx, parent, name, owner); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := parent.ExecContext(ctx, `DROP DATABASE `+name); err != nil {
			t.Error(err)
		}
	})
	db := openRegistryDB(t, name)
	t.Cleanup(func() { closeRegistry(t, db) })
	if err := fsm.EnsureSchema(ctx, db, "fsm"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join("..", "..", "services", svc, "internal", "svc")
	if err := store.Migrate(ctx, db, os.DirFS(dir), "migrations"); err != nil {
		t.Fatal(err)
	}
	return registryDB{name, db}
}

func openRegistryDB(t *testing.T, name string) *sql.DB {
	t.Helper()
	base, err := url.Parse(testkit.DSN())
	if err != nil {
		t.Fatal(err)
	}
	db, err := database(t.Context(), *base, name, "")
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func closeRegistry(t *testing.T, db *sql.DB) {
	t.Helper()
	if err := db.Close(); err != nil {
		t.Error(err)
	}
}

func assertRegistryValue(t *testing.T, db *sql.DB, query, want string) {
	t.Helper()
	var got string
	if err := db.QueryRowContext(t.Context(), query).Scan(&got); err != nil || got != want {
		t.Fatalf("expected %q, got %q (%v)", want, got, err)
	}
}

func execRegistry(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), query); err != nil {
		t.Fatal(err)
	}
}

const sourceRows = `
INSERT INTO spaces(id,owner,name,template,spec,digest) VALUES
    ('space-a','alice','a','default','{}','digest-a'),
    ('space-b','boris','b','default','{}','digest-b');
INSERT INTO skill_imports(space,sources) VALUES ('space-a','{}'), ('space-b','null');
INSERT INTO skill_revisions(space,name,origin,revision,metadata,content,search) VALUES
    ('space-a','alpha','own','r1','{"name":"alpha"}','{"SKILL.md":"T25l"}',to_tsvector('simple','own')),
    ('space-a','alpha','harness-bundled','r2','{"name":"alpha"}','{"SKILL.md":"VHdv"}',to_tsvector('simple','harness')),
    ('space-b','beta','own','r3','{"name":"beta"}','{"SKILL.md":"VGhyZWU="}',to_tsvector('simple','other'));
INSERT INTO skill_selections SELECT space,name,origin,revision FROM skill_revisions;
INSERT INTO skill_sources VALUES ('space-a',true), ('space-b',false);
INSERT INTO skill_choices VALUES ('space-a','alpha','harness-bundled');
INSERT INTO skill_change_receipts VALUES ('space-a','call','call-digest','{"revision":"r2","applied":true}');
INSERT INTO fsm.outbox(kind,machine_id,topic,payload,due_at,done_at,created_at) VALUES
    ('space','space-a','project-skill',decode('000102','hex'),'2026-01-02T00:00:00Z',NULL,'2026-01-01T00:00:00Z'),
    ('space','space-a','project-skill',decode('ff','hex'),'2026-01-02T00:00:00Z','2026-01-02T00:00:00Z','2026-01-01T00:00:00Z'),
    ('space','space-b','project-skill',decode('10','hex'),'2026-01-02T00:00:00Z',NULL,'2026-01-01T00:00:00Z'),
    ('space','space-a','project-skill',decode('000102','hex'),'2026-01-02T00:00:00Z',NULL,'2026-01-01T00:00:00Z'),
    ('space','space-a','remove-sessions',decode('99','hex'),'2026-01-02T00:00:00Z',NULL,'2026-01-01T00:00:00Z');
`
