package svc

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func loadSkillResource(ctx context.Context, db skillQueryer, req thv1.SkillResourceReq) (thv1.SkillResourceResp, error) {
	p := req.Path
	if p == "" {
		p = thv1.SkillFile
	}
	item, err := querySkillResource(ctx, db, req, p)
	if err != nil {
		return thv1.SkillResourceResp{}, err
	}
	if req.Revision != "" && req.Revision != item.entry.Revision {
		return thv1.SkillResourceResp{}, herrors.ErrStale
	}
	if req.Path == "" {
		return thv1.SkillResourceResp{Entry: item.entry, Root: path.Join(thv1.SkillWorkspace, item.entry.Name), Files: item.files, Data: item.data}, nil
	}
	return readSkillResource(storedSkill{entry: item.entry, tree: skillTree{p: item.data}}, req)
}

type skillResourceData struct {
	entry thv1.SkillEntry
	files []string
	data  []byte
}

func querySkillResource(ctx context.Context, db skillQueryer, req thv1.SkillResourceReq, p string) (skillResourceData, error) {
	var item skillResourceData
	var metadata, files []byte
	var data sql.NullString
	err := db.QueryRowContext(ctx, `SELECT metadata,revision,origin,content->>$3::text,
        CASE WHEN $4 THEN (SELECT jsonb_agg(key ORDER BY key) FROM jsonb_object_keys(content) AS f(key))
            ELSE '[]'::jsonb END
        FROM visible_skill_revisions WHERE space=$1 AND name=$2`, req.Space, req.Name, p, req.Path == "").
		Scan(&metadata, &item.entry.Revision, &item.entry.Origin, &data, &files)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !data.Valid) {
		return item, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if err != nil {
		return item, fmt.Errorf("fetch skill resource: %w", err)
	}
	if err := json.Unmarshal(metadata, &item.entry.SkillMetadata); err != nil {
		return item, fmt.Errorf("decode skill metadata: %w", err)
	}
	if err := json.Unmarshal(files, &item.files); err != nil {
		return item, fmt.Errorf("decode resource list: %w", err)
	}
	item.data, err = base64.StdEncoding.DecodeString(data.String)
	if err != nil {
		return item, fmt.Errorf("decode skill file: %w", err)
	}
	return item, nil
}
