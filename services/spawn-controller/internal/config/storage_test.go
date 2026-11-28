package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStorageRequiresIndependentMounts(t *testing.T) {
	t.Parallel()
	storage, err := parseStorage("hhub_hhub-render:/render hhub_hhub-workspace:/workspace-data")
	if err != nil || storage.Render != (VolumeMount{Volume: "hhub_hhub-render", Path: "/render"}) ||
		storage.Workspace != (VolumeMount{Volume: "hhub_hhub-workspace", Path: "/workspace-data"}) {
		t.Fatalf("storage volume mapping: %+v, %v", storage, err)
	}
	for _, raw := range []string{
		"", "render:/render", "render:/render workspace:relative",
		"render:/render render:/different", "render:/render workspace:/render/data",
		"render:/render workspace:/files/../render", "render:/render workspace:/files:rw",
	} {
		if _, err := parseStorage(raw); err == nil {
			t.Errorf("accepted invalid storage mapping %q", raw)
		}
	}
}

func TestWorkspaceStorageRefusesIncompleteTransfer(t *testing.T) {
	t.Parallel()
	storage := Storage{Render: VolumeMount{Path: t.TempDir()}, Workspace: VolumeMount{Path: t.TempDir()}}
	if err := storage.ready(); err != nil {
		t.Fatalf("fresh volumes: %v", err)
	}
	if err := os.Mkdir(filepath.Join(storage.Render.Path, WorkspaceSubtree), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := storage.ready(); err == nil {
		t.Fatal("existing files accepted with no transferred tree")
	}
	if err := os.Mkdir(filepath.Join(storage.Workspace.Path, WorkspaceSubtree), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := storage.ready(); err == nil {
		t.Fatal("workspace accepted without a transfer marker")
	}
	marker := filepath.Join(storage.Workspace.Path, workspaceMigrationMarker)
	if err := os.Symlink(filepath.Join(storage.Workspace.Path, WorkspaceSubtree), marker); err != nil {
		t.Fatal(err)
	}
	if err := storage.ready(); err == nil {
		t.Fatal("workspace accepted with a symlink marker")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, []byte("verified\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := storage.ready(); err != nil {
		t.Fatalf("completed transfer: %v", err)
	}
}
