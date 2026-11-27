package svc

import (
	"errors"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"syscall"
)

const skillRevisionFile = ".hhub-revision"

func readSkillTree(root *os.Root) (skillTree, error) {
	tree := skillTree{}
	total := 0
	err := fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		read, err := skillPackageFile(p, d, len(tree))
		if err != nil || !read {
			return err
		}
		raw, err := skillReadFile(root, p, maxSkillFile+1)
		if err != nil {
			return err
		}
		total += len(raw)
		if len(raw) > maxSkillFile || total > maxSkillTree {
			return fileRefusal("err.skill-limit")
		}
		tree[p] = raw
		return nil
	})
	if err != nil {
		return nil, workspaceIO(err)
	}
	return tree, nil
}

func skillReadFile(root *os.Root, p string, bound int) ([]byte, error) {
	if err := refuseLinks(root, p); err != nil {
		return nil, err
	}
	f, err := root.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, workspaceIO(err)
	}
	defer f.Close() //nolint:errcheck // read-only handle
	info, err := f.Stat()
	if err != nil {
		return nil, workspaceIO(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !singleLinkSkillFile(info, stat, ok) {
		return nil, fileRefusal("err.skill-format")
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(bound)))
	if err != nil {
		return nil, workspaceIO(err)
	}
	return raw, nil
}

func writeSkillDirectory(root *os.Root, destination string, tree skillTree, revision string) error {
	if err := root.MkdirAll(destination, 0o755); err != nil {
		return workspaceIO(err)
	}
	for p, data := range tree {
		target := path.Join(destination, p)
		if err := root.MkdirAll(path.Dir(target), 0o755); err != nil {
			return workspaceIO(err)
		}
		if err := root.WriteFile(target, data, 0o644); err != nil {
			return workspaceIO(err)
		}
	}
	if err := root.WriteFile(path.Join(destination, skillRevisionFile), []byte(revision), 0o644); err != nil {
		return workspaceIO(err)
	}
	return nil
}

func publishSkillTree(root *os.Root, slot string, tree skillTree, revision string) (retErr error) {
	stage := ".hhub-stage-" + newID("skill")
	defer func() {
		if err := root.RemoveAll(stage); err != nil {
			retErr = errors.Join(retErr, workspaceIO(err))
		}
	}()
	if err := writeSkillDirectory(root, stage, tree, revision); err != nil {
		return err
	}
	if err := root.MkdirAll(path.Dir(slot), 0o755); err != nil {
		return workspaceIO(err)
	}
	if err := root.Rename(stage, slot); err != nil {
		if !errors.Is(err, syscall.ENOTEMPTY) && !errors.Is(err, syscall.EEXIST) {
			return workspaceIO(err)
		}
		return exchangeSkill(root, stage, slot)
	}
	return nil
}

func exchangeSkill(root *os.Root, stage, slot string) error {
	backup := ".hhub-stage-" + newID("skill")
	if err := root.Rename(slot, backup); err != nil {
		return workspaceIO(err)
	}
	if err := root.Rename(stage, slot); err != nil {
		return workspaceIO(errors.Join(err, root.Rename(backup, slot)))
	}
	if err := root.RemoveAll(backup); err != nil {
		return workspaceIO(err)
	}
	return nil
}

func skillPackageFile(p string, d fs.DirEntry, count int) (bool, error) {
	if p == "." {
		return false, nil
	}
	if !sv1.ValidSkillPath(p) || strings.Count(p, "/") > 12 || (!d.IsDir() && !d.Type().IsRegular()) {
		return false, fileRefusal("err.skill-format")
	}
	if d.IsDir() {
		return false, nil
	}
	if count >= maxSkillFiles {
		return false, fileRefusal("err.skill-limit")
	}
	return true, nil
}

func singleLinkSkillFile(info fs.FileInfo, stat *syscall.Stat_t, valid bool) bool {
	return info.Mode().IsRegular() && valid && stat.Nlink == 1
}
