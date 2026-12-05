package svc

import (
	"context"
	"fmt"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func loadSkillResource(ctx context.Context, s *Server, req thv1.SkillResourceReq) (thv1.SkillResourceResp, error) {
	space := skillSpace{id: req.Space, volume: s.deps.SkillProjectionsDir}
	if req.Revision == "" {
		item, err := effectiveSkill(ctx, s.db, space, req.Name)
		if err != nil {
			return thv1.SkillResourceResp{}, err
		}
		return readSkillResource(item, req.SkillResource)
	}
	item, err := readStoredSkill(space, s.db.QueryRowContext(ctx, `SELECT metadata,revision,origin
		FROM skill_revisions WHERE space=$1 AND name=$2 AND revision=$3 AND
		(origin='own' OR EXISTS (SELECT 1 FROM visible_skill_revisions v
		WHERE v.space=$1 AND v.name=$2 AND v.revision=$3 AND v.origin=skill_revisions.origin))
		ORDER BY (origin='own') DESC LIMIT 1`, req.Space, req.Name, req.Revision))
	if herrors.CodeOf(err) == herrors.CodeNotFound {
		return thv1.SkillResourceResp{}, herrors.ErrStale
	}
	if err != nil {
		return thv1.SkillResourceResp{}, err
	}
	return readSkillResource(item, req.SkillResource)
}

func readSkillResource(item storedSkill, req thv1.SkillResource) (thv1.SkillResourceResp, error) {
	resource, err := thv1.ReadSkillResource(item.entry, item.tree, req)
	if err != nil {
		return resource, fmt.Errorf("read skill resource: %w", err)
	}
	return resource, nil
}
