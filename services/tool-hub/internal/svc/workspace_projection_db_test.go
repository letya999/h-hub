//go:build hhubdb

package svc

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestWorkspacePrepareAndPurgeAreSpaceScoped(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	dir, projections := t.TempDir(), t.TempDir()
	client := startWorkspaceEndpoint(t, db, dir, projections, "PrepareWorkspace", "PurgeWorkspace")
	spawn := thv1.Client{T: thv1.HTTP{C: client("spawn-controller")}}
	req := workspacePrepareRequest()
	req.Nodes = []sv1.WorkspaceNode{{Path: "/files", Mode: "rw"}, {Path: "/skills/derived"}, {Path: "/inbox"}}
	want := []thv1.WorkspaceMount{
		{Subpath: "workspaces/space-1/files", Path: "/files"},
		{Subpath: "workspaces/space-1/skills/derived", Path: "/skills/derived", ReadOnly: true},
		{Subpath: "workspaces/space-1/inbox", Path: "/inbox", ReadOnly: true},
	}
	for range 2 {
		res, err := spawn.PrepareWorkspace(ctx, req)
		if err != nil || !slices.Equal(res.Mounts, want) {
			t.Fatalf("prepared mounts = %v, err = %v", res.Mounts, err)
		}
	}
	durable := filepath.Join(dir, sv1.WorkspaceSubtree, req.Space)
	projected := filepath.Join(projections, sv1.WorkspaceSubtree, req.Space)
	assertDirectoryMode(t, filepath.Join(durable, "files"), 0o777)
	assertDirectoryMode(t, filepath.Join(projected, "skills", "derived"), 0o755)
	assertPathAbsent(t, filepath.Join(durable, "skills"))
	other := filepath.Join(projections, sv1.WorkspaceSubtree, "other-space")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	purge := thv1.PurgeWorkspaceReq{Space: req.Space, Key: "purge"}
	for range 2 {
		if err := spawn.PurgeWorkspace(ctx, purge); err != nil {
			t.Fatal(err)
		}
	}
	assertPathAbsent(t, durable)
	assertPathAbsent(t, projected)
	assertDirectoryMode(t, other, 0o755)
	if _, err := effectiveSkill(ctx, db, req.Space, platformSkill); herrors.CodeOf(err) != herrors.CodeNotFound {
		t.Fatalf("purged registry lookup returned %v", err)
	}
}

func TestSkillWorkerPreparationPinsSelectedRevisionAndSlots(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	projections := t.TempDir()
	client := startWorkspaceEndpoint(t, db, t.TempDir(), projections, "PrepareSkillWorker", "PurgeSkillWorker")
	spawn := thv1.Client{T: thv1.HTTP{C: client("spawn-controller")}}
	item := installWorkerFixtureSkill(t, db)
	req := thv1.PrepareSkillWorkerReq{Space: "space-1", Worker: "worker-1", Key: "worker-1",
		Skill: wv1.SkillRun{Name: item.entry.Name, Revision: item.entry.Revision, Script: "scripts/run.sh"}}
	path := "workspaces/space-1/.hhub-skill-workers/worker-1"
	target := filepath.Join(projections, path)
	for range 2 {
		res, err := spawn.PrepareSkillWorker(ctx, req)
		if err != nil || res.Subpath != path || !slices.Equal(res.Slots, []string{"API_TOKEN"}) {
			t.Fatalf("worker mount returned %+v, err = %v", res, err)
		}
	}
	pinned := filepath.Join(target, req.Skill.Script)
	body, err := os.ReadFile(pinned)
	if err != nil || string(body) != string(item.tree[req.Skill.Script]) {
		t.Fatalf("worker package content = %q, err = %v", body, err)
	}
	req.Skill.Revision = strings.Repeat("0", 64)
	if _, err := spawn.PrepareSkillWorker(ctx, req); herrors.CodeOf(err) != herrors.CodeStale {
		t.Fatalf("wrong skill revision returned %v, want stale", err)
	}
	req.Skill.Name = "unselected"
	if _, err := spawn.PrepareSkillWorker(ctx, req); herrors.CodeOf(err) != herrors.CodeNotFound {
		t.Fatalf("unselected package returned %v, want not found", err)
	}
	purge := thv1.PurgeSkillWorkerReq{Space: req.Space, Worker: req.Worker, Key: "purge"}
	for range 2 {
		if err := spawn.PurgeSkillWorker(ctx, purge); err != nil {
			t.Fatal(err)
		}
	}
	assertPathAbsent(t, target)
}

func installWorkerFixtureSkill(t *testing.T, db *sql.DB) storedSkill {
	t.Helper()
	tree := skillTree{
		thv1.SkillFile:    []byte("---\nname: report\ndescription: Fixture\n---\n\nGenerate a report.\n"),
		"scripts/run.sh":  []byte("printf report\n"),
		"hhub.skill.yaml": []byte("scripts:\n  scripts/run.sh:\n    credentials: [API_TOKEN]\n"),
	}
	item, err := newStoredSkill("report", "own", tree)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	if err := saveSkillRevision(ctx, tx, "space-1", item); err != nil {
		t.Fatal(err)
	}
	if err := selectSkillRevision(ctx, tx, "space-1", item.entry); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return item
}

func assertDirectoryMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm() != want {
		t.Fatalf("%s directory mode want %v, info = %v, err = %v", path, want, info, err)
	}
}
