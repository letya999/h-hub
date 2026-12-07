package svc

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path"
	"syscall"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/workspacefs"
)

func publishSkillView(root *os.Root, name, revision string) (retErr error) {
	slot := path.Join(registrySkillDir, name)
	if err := workspacefs.RefuseLinks(root, slot); err != nil {
		return fmt.Errorf("check skill projection path: %w", err)
	}
	view, viewErr := root.Lstat(path.Join(slot, skillRevisionMarker))
	stored, storedErr := root.Lstat(path.Join(thv1.SkillRevisionDirectory, revision, skillRevisionMarker))
	if viewErr == nil && storedErr == nil && os.SameFile(view, stored) {
		return nil
	}
	stage := path.Join(registrySkillDir, ".hhub-stage-"+rand.Text())
	defer func() {
		if err := root.RemoveAll(stage); err != nil {
			retErr = errors.Join(retErr, workspacefs.IOError(err))
		}
	}()
	if err := linkSkillRevisionView(root, stage, revision); err != nil {
		return err
	}
	if err := root.Rename(stage, slot); err != nil {
		if !errors.Is(err, syscall.ENOTEMPTY) && !errors.Is(err, syscall.EEXIST) {
			return fmt.Errorf("publish skill projection: %w", workspacefs.IOError(err))
		}
		return exchangeSkill(root, stage, slot)
	}
	return nil
}

func exchangeSkill(root *os.Root, stage, slot string) error {
	backup := path.Join(registrySkillDir, ".hhub-stage-"+rand.Text())
	if err := root.Rename(slot, backup); err != nil {
		return fmt.Errorf("save previous skill projection: %w", workspacefs.IOError(err))
	}
	if err := root.Rename(stage, slot); err != nil {
		return fmt.Errorf("replace skill projection: %w", workspacefs.IOError(errors.Join(err, root.Rename(backup, slot))))
	}
	if err := root.RemoveAll(backup); err != nil {
		return fmt.Errorf("remove previous skill projection: %w", workspacefs.IOError(err))
	}
	return nil
}
