package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
)

const skillTransferMarker = ".hhub-skill-projections-migrated"

// RequireWorkspaceTransfer verifies durable state when spawn's old render tree remains.
func RequireWorkspaceTransfer(root *os.Root) error {
	exists, err := workspaceTreeExists(root)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("workspace transfer subtree is absent")
	}
	return requireRegularMarker(root, ".hhub-workspace-migrated")
}

func checkSkillTransfer(root *os.Root) error {
	exists, err := workspaceTreeExists(root)
	if err != nil || !exists {
		return err
	}
	spaces, err := fs.ReadDir(root.FS(), sv1.WorkspaceSubtree)
	if err != nil {
		return fmt.Errorf("read workspace spaces: %w", err)
	}
	for _, space := range spaces {
		if !space.IsDir() {
			continue
		}
		found, err := workspaceHasSkills(root, space.Name())
		if err != nil {
			return err
		}
		if found {
			return requireRegularMarker(root, skillTransferMarker)
		}
	}
	return nil
}

func workspaceTreeExists(root *os.Root) (bool, error) {
	info, err := root.Lstat(sv1.WorkspaceSubtree)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect workspace space tree: %w", err)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("workspace subtree is not a directory")
	}
	return true, nil
}

func workspaceHasSkills(root *os.Root, space string) (bool, error) {
	skills := path.Join(sv1.WorkspaceSubtree, space, strings.TrimPrefix(sv1.WorkspaceSkillRoot, "/"))
	_, err := root.Lstat(skills)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect workspace skills: %w", err)
	}
	return true, nil
}

func requireRegularMarker(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if err != nil {
		return fmt.Errorf("storage transfer marker %s: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("storage transfer marker %s is not a regular file", name)
	}
	return nil
}

func checkProjectionMount(dir, workspace string) error {
	if !validMountPath(dir) || strings.ContainsAny(dir, ":\\ \t\r\n\x00") {
		return fmt.Errorf("HHUB_SKILL_PROJECTIONS_DIR requires an absolute projections mount")
	}
	if sv1.WorkspaceContains(workspace, dir) || sv1.WorkspaceContains(dir, workspace) {
		return fmt.Errorf("HHUB_SKILL_PROJECTIONS_DIR requires an independent workspace mount")
	}
	return checkStorageDirectory(dir, "skill projections")
}

func checkStorageDirectory(dir, name string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("%s mount: %w", name, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s mount is not a directory", name)
	}
	return nil
}
