package svc

import (
	"context"
	"fmt"
	"path"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

func prepareSkillWorker(s *Server, ctx context.Context, r thv1.PrepareSkillWorkerReq) (thv1.PrepareSkillWorkerResp, error) {
	var out thv1.PrepareSkillWorkerResp
	if err := checkWorkspaceRequest(r.Space, r.Key); err != nil {
		return out, err
	}
	if !sv1.ValidWorkspaceSpace(r.Worker) || len(r.Worker) > 128 {
		return out, fileRefusal("err.invalid-arg")
	}
	if err := r.Skill.Validate(); err != nil {
		return out, fmt.Errorf("skill worker scope: %w", err)
	}
	skillWrites.Lock()
	defer skillWrites.Unlock()
	item, err := selectedWorkerSkill(ctx, s.db, skillSpace{id: r.Space, volume: s.deps.SkillProjectionsDir}, r.Skill)
	if err != nil {
		return out, err
	}
	slots, err := thv1.SkillSlots(item.tree, r.Skill.Script)
	if err != nil {
		return out, fmt.Errorf("inspect worker skill slots: %w", err)
	}
	return thv1.PrepareSkillWorkerResp{
		Subpath: path.Join(sv1.WorkspaceSubtree, r.Space, thv1.SkillRevisionDirectory, r.Skill.Revision),
		Slots:   slots,
	}, nil
}
