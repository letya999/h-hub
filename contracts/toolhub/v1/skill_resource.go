package v1

import (
	"maps"
	"path"
	"slices"

	herrors "github.com/letya999/h-hub/shared/errors"
)

func ReadSkillResource(entry SkillEntry, tree map[string][]byte, req SkillResource) (SkillResourceResp, error) {
	out := SkillResourceResp{Root: path.Join(SkillWorkspace, entry.Name), Entry: entry}
	if req.Path == "" {
		out.Data = tree[SkillFile]
		out.Files = slices.Sorted(maps.Keys(tree))
		return out, nil
	}
	if !ValidSkillPath(req.Path) || req.Revision == "" || req.Offset < 0 {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	data, ok := tree[req.Path]
	if !ok || req.Offset > len(data) {
		return out, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	const chunk = 48 << 10
	end := min(req.Offset+chunk, len(data))
	out.Data = data[req.Offset:end]
	if end < len(data) {
		out.NextOffset = end
	}
	return out, nil
}

func (r SkillResource) Validate() error {
	if !ValidSkillName(r.Name) || r.Offset < 0 {
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if r.Path == "" {
		return nil
	}
	if !ValidSkillPath(r.Path) || r.Revision == "" {
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return nil
}

func (r SkillInventoryReq) PageLimit() (int, error) {
	if len(r.Query) > 256 || r.Offset < 0 || r.Offset > 10000 || r.Limit < 0 || r.Limit > 100 {
		return 0, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	limit := r.Limit
	if limit == 0 {
		limit = 50
	}
	return limit, nil
}
