//go:build hhubdb

package main

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/letya999/h-hub/shared/store"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestSourceRetirementRequiresVerifiedTransferAndPreservesNewOwner(t *testing.T) {
	t.Parallel()
	source, target := registryFixture(t)
	schema := os.DirFS(filepath.Join("..", "..", "services", "spawn-controller", "internal", "svc"))
	if err := store.Migrate(t.Context(), source.pool, schema, "migrations"); err == nil || !strings.Contains(err.Error(), "skill-cutover") {
		t.Fatalf("service startup against unmigrated data: %v", err)
	}
	assertRegistryValue(t, source.pool, "SELECT count(*)::text FROM skill_revisions", "3")
	if err := retireVerified(t.Context(), source, target, schema); err == nil || !strings.Contains(err.Error(), "requires verified") {
		t.Fatalf("missing cutover: %v", err)
	}
	if _, err := transfer(t.Context(), source, target, cutoverMode, sourceSchema()); err != nil {
		t.Fatal(err)
	}
	execRegistry(t, target.pool, `INSERT INTO skill_revisions(space,name,origin,revision,metadata,content,search)
		SELECT space,name,origin,'new',metadata,content,search FROM skill_revisions WHERE space='space-a' AND revision='r2';
		UPDATE skill_selections SET revision='new' WHERE space='space-a' AND name='alpha' AND origin='harness-bundled';
		INSERT INTO fsm.outbox(kind,machine_id,topic,payload) VALUES ('space','space-a','project-skill',decode('abcd','hex'))`)
	execRegistry(t, target.pool, `INSERT INTO skill_change_receipts VALUES ('space-a','new','post-transfer','{"revision":"new"}')`)
	old := source.pool
	base, err := url.Parse(testkit.DSN())
	if err != nil {
		t.Fatal(err)
	}
	source.pool, err = retirementConnection(t.Context(), *base, source.name, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeRegistry(t, source.pool) })
	stopRegistryPeer(t, source.pool, old)
	for range 2 {
		if err := retireVerified(t.Context(), source, target, schema); err != nil {
			t.Fatal(err)
		}
	}
	verifySourceRetired(t, source)
	assertRegistryValue(t, target.pool, `SELECT revision FROM visible_skill_revisions WHERE space='space-a' AND name='alpha'`, "new")
	assertRegistryValue(t, target.pool, `SELECT count(*)::text FROM fsm.outbox WHERE topic='project-skill' AND encode(payload,'hex')='abcd'`, "1")
	assertRegistryValue(t, target.pool, `SELECT response->>'revision' FROM skill_change_receipts WHERE key='new'`, "new")
	assertRegistryValue(t, source.pool, `SELECT count(*)::text FROM fsm.outbox WHERE topic='remove-sessions' AND done_at IS NULL AND encode(payload,'hex')='99'`, "1")
	assertRegistryValue(t, source.pool, `SELECT count(*)::text FROM fsm.outbox WHERE topic='project-skill' AND done_at IS NOT NULL`, "4")
}

func TestFreshSpawnSchemaRetiresEmptySource(t *testing.T) {
	t.Parallel()
	source := createRegistryDB(t, "spawn-controller")
	schema := os.DirFS(filepath.Join("..", "..", "services", "spawn-controller", "internal", "svc"))
	if err := store.Migrate(t.Context(), source.pool, schema, "migrations"); err != nil {
		t.Fatal(err)
	}
	verifySourceRetired(t, source)
}

func verifySourceRetired(t *testing.T, source registryDB) {
	t.Helper()
	relations, _, err := registryRelations(t.Context(), source.pool)
	if err != nil || relations != 0 {
		t.Fatalf("source registry: %d tables remain: %v", relations, err)
	}
	assertRegistryValue(t, source.pool, `SELECT (to_regclass('visible_skill_revisions') IS NULL)::text`, "true")
	assertRegistryValue(t, source.pool, `SELECT count(*)::text FROM fsm.outbox WHERE topic='project-skill' AND done_at IS NULL`, "0")
}

func TestSourceRetirementPreservesMixedEraBackup(t *testing.T) {
	t.Parallel()
	source, target := createPassportSource(t), createRegistryDB(t, "tool-hub")
	schema := os.DirFS(filepath.Join("..", "..", "services", "spawn-controller", "internal", "svc"))
	execRegistry(t, target.pool, `INSERT INTO skill_registry_cutover VALUES(true)`)
	if err := retireVerified(t.Context(), source, target, schema); err == nil || !strings.Contains(err.Error(), "pre-registry skill seeds") {
		t.Fatalf("mixed-era backup should preserve original passports: %v", err)
	}
	assertRegistryValue(t, source.pool, `SELECT max(num)::text FROM schema_migrations`, "5")
}

func TestMarkedTargetMissingHistoricalPassportSeedKeepsSource(t *testing.T) {
	t.Parallel()
	source, target := createPassportSource(t), createRegistryDB(t, "tool-hub")
	schema := os.DirFS(filepath.Join("..", "..", "services", "spawn-controller", "internal", "svc"))
	if err := materializeSource(t.Context(), source.pool, schema); err != nil {
		t.Fatal(err)
	}
	execRegistry(t, target.pool, `INSERT INTO skill_registry_cutover VALUES(true);
		INSERT INTO skill_imports(space,sources) VALUES ('old-space','null');
		INSERT INTO skill_revisions(space,name,origin,revision,metadata,content,search)
		VALUES ('old-space','archived-skill','platform','other','{}','{"SKILL.md":"b3RoZXI="}','')`)
	if err := retireVerified(t.Context(), source, target, schema); err == nil || !strings.Contains(err.Error(), "unaccounted") {
		t.Fatalf("retirement with a missing historical skill: %v", err)
	}
	assertRegistryValue(t, source.pool, `SELECT sources->>'archived-skill' FROM skill_imports WHERE space='old-space'`, "archived instructions")
	execRegistry(t, target.pool, `INSERT INTO skill_revisions(space,name,origin,revision,metadata,content,search)
		VALUES ('old-space','archived-skill','platform','original','{}',
			jsonb_build_object('SKILL.md',replace(encode(convert_to(
				E'---\nname: archived-skill\ndescription: archived instructions\n---\n\narchived instructions',
				'UTF8'),'base64'), E'\n','')),'')`)
	if err := checkSourceSeeds(t.Context(), lastSourceRegistryMigration, source.pool, target.pool); err != nil {
		t.Fatalf("exact archived text remains available: %v", err)
	}
}
