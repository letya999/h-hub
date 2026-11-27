package svc

import (
	"context"
	"database/sql"
	"slices"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func authorizeSkillWorker(ctx context.Context, tx *sql.Tx, sp spaceRow, skill wv1.SkillRun) error {
	item, err := selectedWorkerSkill(ctx, tx, sp.id, skill)
	if err != nil {
		return err
	}
	slots, err := skillSlots(item.tree, skill.Script)
	if err != nil {
		return err
	}
	doc, err := specPassports(sp)
	if err != nil {
		return err
	}
	return skillWorkerGrants(doc.Grants.Allow, len(slots) > 0)
}

func skillWorkerGrants(grants []string, needsCredentials bool) error {
	if slices.Contains(grants, "terminal.exec") && slices.Contains(grants, "skills.read") &&
		(!needsCredentials || slices.Contains(grants, "skills.use_credentials")) {
		return nil
	}
	return herrors.New(herrors.CodeForbidden, "err.tool-denied")
}

func selectedWorkerSkill(ctx context.Context, db skillQueryer, space string, skill wv1.SkillRun) (storedSkill, error) {
	item, err := effectiveSkill(ctx, db, space, skill.Name)
	if err != nil {
		return item, err
	}
	if item.entry.Revision != skill.Revision {
		return item, herrors.ErrStale
	}
	if _, exists := item.tree[skill.Script]; !exists {
		return item, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	return item, nil
}
