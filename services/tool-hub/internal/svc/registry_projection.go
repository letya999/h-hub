package svc

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"syscall"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const (
	registrySkillDir        = "skills"
	registryProjectionReady = ".hhub-registry-ready"
)

func ensureRegistrySpace(s *Server, ctx context.Context, space string) error {
	if !sv1.ValidWorkspaceSpace(space) {
		return fileRefusal("err.invalid-arg")
	}
	skillWrites.Lock()
	defer skillWrites.Unlock()
	var seed string
	if err := s.db.QueryRowContext(ctx, `SELECT coalesce(
	    (SELECT sources::text FROM skill_imports WHERE space=$1), '{}')`, space).Scan(&seed); err != nil {
		return fmt.Errorf("inspect skill import: %w", err)
	}
	if seed == "false" {
		return herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	root, err := openRegistryProjection(s, space)
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // directory handle
	ready, err := hasRegistryProjection(root)
	if err != nil {
		return err
	}
	if ready && seed == "null" {
		return nil
	}
	skills, err := ensureRegistrySkillDir(root)
	if err != nil {
		return err
	}
	defer skills.Close() //nolint:errcheck // directory handle
	if seed != "null" {
		if err := ensureSkillStore(ctx, s.db, space, skills); err != nil {
			return err
		}
	}
	if err := reconcileRegistrySkills(s, ctx, space, skills); err != nil {
		return err
	}
	return recordRegistryProjection(root)
}

func hasRegistryProjection(root *os.Root) (bool, error) {
	marker, err := root.Lstat(registryProjectionReady)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, workspaceIO(err)
	}
	if !marker.Mode().IsRegular() {
		return false, fileRefusal("err.skill-format")
	}
	skills, err := root.Lstat(registrySkillDir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, workspaceIO(err)
	}
	if !skills.IsDir() {
		return false, fileRefusal("err.skill-format")
	}
	return true, nil
}

func recordRegistryProjection(root *os.Root) error {
	f, err := root.OpenFile(registryProjectionReady, os.O_CREATE|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return workspaceIO(err)
	}
	if err := f.Close(); err != nil {
		return workspaceIO(err)
	}
	return nil
}

func openRegistrySkills(s *Server, space string) (*os.Root, error) {
	root, err := openRegistryProjection(s, space)
	if err != nil {
		return nil, err
	}
	defer root.Close() //nolint:errcheck // parent directory handle
	return ensureRegistrySkillDir(root)
}

func ensureRegistrySkillDir(root *os.Root) (*os.Root, error) {
	if err := refuseWorkspaceLinks(root, registrySkillDir); err != nil {
		return nil, err
	}
	if err := root.MkdirAll(registrySkillDir, 0o755); err != nil {
		return nil, workspaceIO(err)
	}
	return openWorkspaceNode(root, registrySkillDir)
}

func reconcileRegistrySkills(s *Server, ctx context.Context, space string, root *os.Root) error {
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM visible_skill_revisions WHERE space=$1 ORDER BY name`, space)
	if err != nil {
		return fmt.Errorf("find selected skills: %w", err)
	}
	names, err := scanSkillNames(rows)
	if err != nil {
		return err
	}
	visible := make(map[string]bool, len(names))
	for _, name := range names {
		if !thv1.ValidSkillName(name) {
			return fileRefusal("err.skill-format")
		}
		if err := syncSkillProjection(ctx, s.db, space, name, root); err != nil {
			return err
		}
		visible[name] = true
	}
	return removeUnselectedSkillProjections(root, visible)
}

func removeUnselectedSkillProjections(root *os.Root, visible map[string]bool) error {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return workspaceIO(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if !visible[name] && (thv1.ValidSkillName(name) || strings.HasPrefix(name, ".hhub-stage-")) {
			if err := root.RemoveAll(name); err != nil {
				return workspaceIO(err)
			}
		}
	}
	return nil
}
