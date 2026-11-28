package svc

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const skillWorkerSubtree = ".hhub-skill-workers"

func prepareSkillWorker(s *Server, ctx context.Context, r thv1.PrepareSkillWorkerReq) (thv1.PrepareSkillWorkerResp, error) {
	var out thv1.PrepareSkillWorkerResp
	rel, err := skillWorkerPath(r.Space, r.Worker, r.Key)
	if err != nil {
		return out, err
	}
	if err := r.Skill.Validate(); err != nil {
		return out, fmt.Errorf("skill worker scope: %w", err)
	}
	skillWrites.Lock()
	defer skillWrites.Unlock()
	item, err := selectedWorkerSkill(ctx, s.db, r.Space, r.Skill)
	if err != nil {
		return out, err
	}
	slots, err := skillSlots(item.tree, r.Skill.Script)
	if err != nil {
		return out, err
	}
	space, err := openRegistryProjection(s, r.Space)
	if err != nil {
		return out, err
	}
	defer space.Close() //nolint:errcheck // directory handle
	if err := prepareSkillWorkerTree(space, rel, item); err != nil {
		return out, err
	}
	return thv1.PrepareSkillWorkerResp{Subpath: path.Join(sv1.WorkspaceSubtree, r.Space, rel), Slots: slots}, nil
}

func prepareSkillWorkerTree(root *os.Root, rel string, item storedSkill) error {
	if err := refuseWorkspaceLinks(root, rel); err != nil {
		return err
	}
	info, err := root.Lstat(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return publishSkillTree(root, rel, item.tree, item.entry.Revision)
	}
	if err != nil {
		return workspaceIO(err)
	}
	if !info.IsDir() {
		return fileRefusal("err.skill-format")
	}
	revision, err := readWorkspaceSkillFile(root, path.Join(rel, skillRevisionFile), 64)
	if err != nil {
		return err
	}
	if string(revision) != item.entry.Revision {
		return herrors.ErrStale
	}
	return nil
}

func purgeSkillWorker(s *Server, ctx context.Context, r thv1.PurgeSkillWorkerReq) error {
	rel, err := skillWorkerPath(r.Space, r.Worker, r.Key)
	if err != nil {
		return err
	}
	return removeRegistryProjection(s, ctx, path.Join(sv1.WorkspaceSubtree, r.Space, rel))
}

func skillWorkerPath(space, worker, key string) (string, error) {
	if err := checkWorkspaceRequest(space, key); err != nil {
		return "", err
	}
	if !sv1.ValidWorkspaceSpace(worker) || len(worker) > 128 {
		return "", fileRefusal("err.invalid-arg")
	}
	return path.Join(skillWorkerSubtree, worker), nil
}
