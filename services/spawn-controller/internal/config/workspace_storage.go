package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
)

// previousWorkspace detects data that must be transferred before a launch.
func previousWorkspace(dir string) (bool, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false, fmt.Errorf("open storage %s: %w", dir, err)
	}
	defer root.Close() //nolint:errcheck // directory handle
	info, err := root.Lstat(sv1.WorkspaceSubtree)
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
