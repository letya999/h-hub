package svc

import (
	"crypto/rand"
	"errors"
	"os"
	"path"
	"syscall"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

const skillRevisionFile = ".hhub-revision"

func writeSkillDirectory(root *os.Root, destination string, tree skillTree, revision string) error {
	if err := root.MkdirAll(destination, 0o755); err != nil {
		return workspaceIO(err)
	}
	for p, data := range tree {
		if !thv1.ValidSkillPath(p) {
			return fileRefusal("err.skill-format")
		}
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
	stage := ".hhub-stage-" + rand.Text()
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
	backup := ".hhub-stage-" + rand.Text()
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
