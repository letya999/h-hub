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

func TestPreviousWorkspaceRequiresTransfer(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if previous, err := previousWorkspace(root); err != nil || previous {
		t.Fatalf("fresh render volume: %v, %v", previous, err)
	}
	if err := os.Mkdir(filepath.Join(root, "workspaces"), 0o755); err != nil {
		t.Fatal(err)
	}
	if previous, err := previousWorkspace(root); err != nil || !previous {
		t.Fatalf("existing render workspace: %v, %v", previous, err)
	}
}
