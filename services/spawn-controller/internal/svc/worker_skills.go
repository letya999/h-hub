package svc

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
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

func skillWorkerTree(s *Server, ctx context.Context, w worker.Record, mounts []backend.WorkspaceMount) ([]backend.WorkspaceMount, error) {
	if w.Scope == "" {
		return mounts, nil
	}
	skill, err := readWorkerSkill(w.Scope)
	if err != nil {
		return nil, err
	}
	item, err := selectedWorkerSkill(ctx, s.db, w.Space, skill)
	if err != nil {
		return nil, err
	}
	slots, err := skillSlots(item.tree, skill.Script)
	if err != nil {
		return nil, err
	}
	if len(slots) > 0 {
		for i := range mounts {
			mounts[i].ReadOnly = true
		}
	}
	rel := path.Join(workspaceStorage, w.Space, ".hhub-skill-workers", w.ID)
	root, err := os.OpenRoot(s.deps.Storage.Projections.Path)
	if err != nil {
		return nil, workspaceIO(err)
	}
	defer root.Close() //nolint:errcheck // directory handle
	if err := publishSkillTree(root, rel, item.tree, item.entry.Revision); err != nil {
		return nil, err
	}
	return append(mounts, backend.WorkspaceMount{Subpath: rel, Path: path.Join(ownSkillRoot, skill.Name),
		ReadOnly: true, Volume: s.deps.Storage.Projections.Volume}), nil
}

func skillWorkerMounts(doc Passports, scope string, mounts []backend.WorkspaceMount) []backend.WorkspaceMount {
	mounts = slices.DeleteFunc(mounts, func(m backend.WorkspaceMount) bool {
		return m.Path == ownSkillRoot || (scope != "" && !slices.Contains(doc.Grants.Allow, "workspace.read"))
	})
	if scope != "" && !slices.Contains(doc.Grants.Allow, "workspace.write") {
		for i := range mounts {
			mounts[i].ReadOnly = true
		}
	}
	return mounts
}

func clearSkillWorkerTree(s *Server, ctx context.Context, w worker.Record) error {
	if w.Scope == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("remove skill worker tree: %w", err)
	}
	target := filepath.Join(s.deps.Storage.Projections.Path, workspaceStorage, w.Space, ".hhub-skill-workers", w.ID)
	if err := os.RemoveAll(target); err != nil {
		return workspaceIO(err)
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
