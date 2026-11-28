package svc

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

func ownerSkillChange(s *Server, ctx context.Context, space skillSpace, r thv1.SkillSourceReq) (thv1.SkillSourceResp, error) {
	var out thv1.SkillSourceResp
	if r.Edit == nil || !editableSkillName(r.Edit.Name) || !validSkillChangeKey(r.Key) {
		return out, fileRefusal("err.invalid-arg")
	}
	err := withRegistryMutation(s, ctx, space.id, func(tx *sql.Tx) error {
		change, err := changeSkillOnce(ctx, tx, space, thv1.SkillChangeReq{SkillEdit: *r.Edit, Expected: r.Revision, Key: r.Key})
		out.Change = &change
		return err
	})
	return out, err
}

func skillZip(item storedSkill) ([]byte, error) {
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	for _, p := range slices.Sorted(maps.Keys(item.tree)) {
		f, err := writer.Create(path.Join(item.entry.Name, p))
		if err != nil {
			return nil, errors.Join(err, writer.Close())
		}
		if _, err := f.Write(item.tree[p]); err != nil {
			return nil, errors.Join(err, writer.Close())
		}
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("finish skill export: %w", err)
	}
	return data.Bytes(), nil
}

func exportSkill(ctx context.Context, tx *sql.Tx, space skillSpace, req thv1.SkillChangeReq) (thv1.SkillChangeResp, error) {
	var out thv1.SkillChangeResp
	item, err := effectiveSkill(ctx, tx, space.id, req.Name)
	if req.Revision != "" {
		item, err = storedOwnSkill(ctx, tx, space.id, req.Name, req.Revision)
	}
	if err != nil {
		return out, err
	}
	data, err := skillZip(item)
	if err != nil {
		return out, err
	}
	filename := req.Name + "-" + item.entry.Revision[:12] + ".zip"
	if _, err := space.files.skillWorkspaceWrite(ctx, skillWorkspaceWriteReq{
		Space: space.id, Filename: filename, Key: req.Key, Archive: data,
	}); err != nil {
		return out, fmt.Errorf("write workspace skill: %w", err)
	}
	return thv1.SkillChangeResp{Applied: true, Revision: item.entry.Revision, Path: "files/" + filename}, nil
}
