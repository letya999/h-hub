package svc

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/spawn-controller/internal/backend"
	"github.com/letya999/h-hub/services/spawn-controller/internal/worker"
)

func skillWorkerKey(req sv1.ClaimWorkerReq) (string, error) {
	if req.Skill == nil {
		return "", nil
	}
	if err := req.Skill.Validate(); err != nil {
		return "", fmt.Errorf("skill worker scope: %w", err)
	}
	data, err := json.Marshal(req.Skill)
	if err != nil {
		return "", fmt.Errorf("encode skill worker scope: %w", err)
	}
	return string(data), nil
}

func prepareSkillWorker(s *Server, ctx context.Context, w worker.Record) (thv1.PrepareSkillWorkerResp, skillLease, error) {
	var lease skillLease
	skill, err := readWorkerSkill(w.Scope)
	if err != nil {
		return thv1.PrepareSkillWorkerResp{}, lease, err
	}
	client, err := workspaceClient(s, ctx)
	if err != nil {
		return thv1.PrepareSkillWorkerResp{}, lease, err
	}
	out, err := client.PrepareSkillWorker(ctx, thv1.PrepareSkillWorkerReq{
		Space: w.Space, Worker: w.ID, Key: "prepare/" + w.Generation, Skill: skill,
	})
	if err != nil {
		return out, lease, fmt.Errorf("prepare skill worker: %w", err)
	}
	want := path.Join(sv1.WorkspaceSubtree, w.Space, ".hhub-skill-workers", w.ID)
	if out.Subpath != want {
		return out, lease, fmt.Errorf("skill worker mount plan does not match the worker")
	}
	return out, skillLease{skill: skill, slots: out.Slots}, nil
}

func appendSkillWorker(s *Server, ctx context.Context, w worker.Record, plan *workerPlan) error {
	prepared, lease, err := prepareSkillWorker(s, ctx, w)
	if err != nil {
		return err
	}
	if err := wv1.ValidateSkillGrants(plan.grants, len(lease.slots) > 0); err != nil {
		return fmt.Errorf("skill worker grants: %w", err)
	}
	if len(lease.slots) > 0 {
		for i := range plan.launch.Workspace {
			plan.launch.Workspace[i].ReadOnly = true
		}
	}
	plan.lease = lease
	plan.launch.Workspace = append(plan.launch.Workspace, backend.WorkspaceMount{
		Subpath: prepared.Subpath, Path: path.Join(sv1.WorkspaceSkillRoot, lease.skill.Name),
		ReadOnly: true, Volume: s.deps.Storage.Projections.Volume,
	})
	return nil
}

func skillWorkerMounts(doc Passports, scope string, mounts []backend.WorkspaceMount) []backend.WorkspaceMount {
	mounts = slices.DeleteFunc(mounts, func(m backend.WorkspaceMount) bool {
		return sv1.WorkspaceContains(sv1.WorkspaceSkillRoot, m.Path) || (scope != "" && !slices.Contains(doc.Grants.Allow, "workspace.read"))
	})
	if scope != "" && !slices.Contains(doc.Grants.Allow, "workspace.write") {
		for i := range mounts {
			mounts[i].ReadOnly = true
		}
	}
	return mounts
}

func clearSkillWorkerTree(s *Server, ctx context.Context, w worker.Record) error {
	if w.Scope == "" || strings.HasPrefix(w.Scope, "cli/") {
		return nil
	}
	client, err := workspaceClient(s, ctx)
	if err != nil {
		return err
	}
	if err := client.PurgeSkillWorker(ctx, thv1.PurgeSkillWorkerReq{
		Space: w.Space, Worker: w.ID, Key: "purge/" + w.Generation,
	}); err != nil {
		return fmt.Errorf("purge skill worker: %w", err)
	}
	return nil
}

func readWorkerSkill(scope string) (wv1.SkillRun, error) {
	var skill wv1.SkillRun
	if err := json.Unmarshal([]byte(scope), &skill); err != nil {
		return skill, fmt.Errorf("decode worker scope: %w", err)
	}
	if err := skill.Validate(); err != nil {
		return skill, fmt.Errorf("validate worker scope: %w", err)
	}
	return skill, nil
}
