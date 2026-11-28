package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceMountRequiresCompletedSkillTransfer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := checkWorkspaceMount(dir); err != nil {
		t.Fatalf("fresh mount refused: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "workspaces", "space-1", "files"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := checkWorkspaceMount(dir); err != nil {
		t.Fatalf("mount without derived data refused: %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "workspaces", "space-1", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := checkWorkspaceMount(dir); err == nil {
		t.Fatal("mount with untransferred skills accepted")
	}
	marker := filepath.Join(dir, skillTransferMarker)
	target := filepath.Join(dir, "other")
	if err := os.WriteFile(target, []byte("verified"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, marker); err != nil {
		t.Fatal(err)
	}
	if err := checkWorkspaceMount(dir); err == nil {
		t.Fatal("symlink accepted as transfer marker")
	}
	if err := os.Rename(target, marker); err != nil {
		t.Fatal(err)
	}
	if err := checkWorkspaceMount(dir); err != nil {
		t.Fatalf("mount with published transfer refused: %v", err)
	}
}

func TestSkillProjectionsRequireAnIndependentMount(t *testing.T) {
	t.Parallel()
	durable, projections := t.TempDir(), t.TempDir()
	if err := checkProjectionMount(projections, durable); err != nil {
		t.Fatalf("projection mount: %v", err)
	}
	for _, value := range []string{"", "relative", "projected:" + projections, durable,
		filepath.Join(durable, "nested"), filepath.Join(projections, "absent")} {
		if err := checkProjectionMount(value, durable); err == nil {
			t.Fatalf("invalid projection mount accepted: %q", value)
		}
	}
}
