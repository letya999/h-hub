package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// WorkspaceSubtree is the per-space directory tree on the workspace volume.
const WorkspaceSubtree = "workspaces"

const workspaceMigrationMarker = ".hhub-workspace-migrated"

// ready refuses startup while an existing render workspace
// has no completed transfer to the durable volume.
func (storage Storage) ready() error {
	previous, err := workspaceDirectory(storage.Render.Path)
	if err != nil {
		return err
	}
	current, err := workspaceDirectory(storage.Workspace.Path)
	if err != nil || !previous {
		return err
	}
	return requireWorkspaceTransfer(storage.Workspace.Path, current)
}

func requireWorkspaceTransfer(dir string, current bool) error {
	marker, err := os.Lstat(filepath.Join(dir, workspaceMigrationMarker))
	if err != nil {
		return fmt.Errorf("workspace transfer required before startup: %w", err)
	}
	if !current || !marker.Mode().IsRegular() {
		return fmt.Errorf("workspace transfer required before startup")
	}
	return nil
}

func workspaceDirectory(dir string) (bool, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false, fmt.Errorf("open storage %s: %w", dir, err)
	}
	defer root.Close() //nolint:errcheck // directory handle
	info, err := root.Lstat(WorkspaceSubtree)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect workspace tree in %s: %w", dir, err)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("workspace tree in %s is not a directory", dir)
	}
	return true, nil
}
