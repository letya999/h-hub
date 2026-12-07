package svc

import (
	"context"
	"database/sql"
	"fmt"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func registrySkillChange(s *Server, ctx context.Context, req thv1.SkillChangeReq) (thv1.SkillChangeResp, error) {
	var out thv1.SkillChangeResp
	if !editableSkillName(req.Name) || !validSkillChangeKey(req.Key) {
		return out, fileRefusal("err.invalid-arg")
	}
	if _, err := registrySkillScope(s, ctx, req.SkillInventoryReq); err != nil {
		return out, err
	}
	space := skillSpace{id: req.Space, files: &s.workspace, volume: s.deps.SkillProjectionsDir}
	err := withRegistryMutation(s, ctx, space.id, func(tx *sql.Tx) error {
		change, err := changeSkillOnce(ctx, tx, space, req)
		out = change
		return err
	})
	return out, err
}

func changeOwnSkill(ctx context.Context, tx *sql.Tx, space skillSpace, req thv1.SkillChangeReq) (thv1.SkillChangeResp, error) {
	var out thv1.SkillChangeResp
	if req.Action == "export" {
		return exportSkill(ctx, tx, space, req)
	}
	current, err := ownSkillRevision(ctx, tx, space.id, req.Name)
	if err != nil {
		return out, err
	}
	if current != req.BaseRevision {
		return out, herrors.ErrStale
	}
	if req.Action == "archive" {
		return archiveOwnSkill(ctx, tx, space, req)
	}
	item, err := planSkillChange(ctx, tx, space, req)
	if err != nil {
		return out, err
	}
	out.Revision = item.entry.Revision
	out.Files, err = changedSkillFiles(ctx, tx, space, item, current)
	if err != nil {
		return out, err
	}
	out.Approval = thv1.SkillHasScripts(item.tree)
	if out.Approval && req.Expected == "" {
		return out, saveSkillRevision(ctx, tx, space, item)
	}
	if req.Expected != "" && req.Expected != item.entry.Revision {
		return out, herrors.ErrStale
	}
	if err := publishStoredSkill(ctx, tx, space, item); err != nil {
		return out, err
	}
	out.Applied = true
	return out, nil
}

func archiveOwnSkill(ctx context.Context, tx *sql.Tx, space skillSpace, change thv1.SkillChangeReq) (thv1.SkillChangeResp, error) {
	if change.BaseRevision == "" {
		return thv1.SkillChangeResp{}, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM skill_selections WHERE space=$1 AND name=$2 AND origin='own'`, space.id, change.Name); err != nil {
		return thv1.SkillChangeResp{}, fmt.Errorf("archive own skill: %w", err)
	}
	return thv1.SkillChangeResp{Applied: true}, nil
}

func ownSkillRevision(ctx context.Context, tx *sql.Tx, space, name string) (string, error) {
	var rev string
	if err := tx.QueryRowContext(ctx, `SELECT coalesce((
        SELECT revision FROM skill_selections WHERE space=$1 AND name=$2 AND origin='own'),'')`, space, name).Scan(&rev); err != nil {
		return "", fmt.Errorf("read current own skill revision: %w", err)
	}
	return rev, nil
}

func storedOwnSkill(ctx context.Context, tx *sql.Tx, space skillSpace, name, rev string) (storedSkill, error) {
	return readStoredSkill(space, tx.QueryRowContext(ctx, `SELECT metadata,revision,origin FROM skill_revisions
		WHERE space=$1 AND name=$2 AND origin='own' AND revision=$3`, space.id, name, rev))
}

func planSkillChange(ctx context.Context, tx *sql.Tx, space skillSpace, req thv1.SkillChangeReq) (storedSkill, error) {
	var out storedSkill
	var tree skillTree
	switch req.Action {
	case "restore":
		return storedOwnSkill(ctx, tx, space, req.Name, req.Revision)
	case "install":
		candidate, err := importWorkspaceSkill(ctx, space, req)
		if err != nil {
			return out, err
		}
		tree = candidate
	case "create":
		if req.Content == nil || req.BaseRevision != "" {
			return out, fileRefusal("err.invalid-arg")
		}
		tree = skillTree{thv1.SkillFile: []byte(*req.Content)}
	case "write", "edit", "remove", "move":
		base, err := storedOwnSkill(ctx, tx, space, req.Name, req.BaseRevision)
		if err != nil {
			return out, err
		}
		tree = base.tree
		if err := thv1.EditSkillTree(tree, req.SkillEdit); err != nil {
			return out, fmt.Errorf("edit skill tree: %w", err)
		}
	default:
		return out, fileRefusal("err.invalid-arg")
	}
	return newStoredSkill(req.Name, "own", tree)
}

func importWorkspaceSkill(ctx context.Context, space skillSpace, req thv1.SkillChangeReq) (skillTree, error) {
	out, err := space.files.skillWorkspaceRead(ctx, skillWorkspaceReadReq{
		Space: space.id, Path: req.SkillEdit.Source, Name: req.Name, Key: req.Key})
	if err != nil {
		return nil, fmt.Errorf("read workspace skill: %w", err)
	}
	if out.Archive != nil {
		wrappedValue, operationErr := thv1.DecodeSkillPackage(out.Archive)
		return wrappedValue, herrors.Context("import workspace skill", operationErr)
	}
	return skillTree(out.Files), nil
}

func changedSkillFiles(ctx context.Context, tx *sql.Tx, space skillSpace, candidate storedSkill, base string) ([]string, error) {
	before, err := beforeSkillChange(ctx, tx, space, candidate.entry.Name, base)
	if err != nil {
		return nil, err
	}
	return thv1.DiffSkillFiles(before, candidate.tree), nil
}

func beforeSkillChange(ctx context.Context, tx *sql.Tx, space skillSpace, name, base string) (skillTree, error) {
	if base == "" {
		return nil, nil
	}
	item, err := storedOwnSkill(ctx, tx, space, name, base)
	return item.tree, err
}

func validSkillChangeKey(key string) bool { return key != "" && len(key) <= 256 }

func editableSkillName(name string) bool {
	return name != platformSkill && thv1.ValidSkillName(name)
}
