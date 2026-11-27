package svc

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
)

func ownerSkillChange(s *Server, ctx context.Context, space skillSpace, r sv1.SkillSourceReq) (sv1.SkillSourceResp, error) {
	var out sv1.SkillSourceResp
	if r.Edit == nil || !editableSkillName(r.Edit.Name) || !validSkillChangeKey(r.Key) {
		return out, fileRefusal("err.invalid-arg")
	}
	err := withSkillSourceTx(s, ctx, func(tx *sql.Tx) error {
		change, err := changeSkillOnce(ctx, tx, space, sv1.SkillChangeReq{SkillEdit: *r.Edit, Expected: r.Revision, Key: r.Key})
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

func exportSkill(ctx context.Context, tx *sql.Tx, space skillSpace, req sv1.SkillChangeReq) (sv1.SkillChangeResp, error) {
	var out sv1.SkillChangeResp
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
	dir, err := openWorkspaceNode(space.dir, "files")
	if err != nil {
		return out, err
	}
	defer dir.Close() //nolint:errcheck // read-only directory handle
	filename := req.Name + "-" + item.entry.Revision[:12] + ".zip"
	if err := writeSkillExport(dir, filename, data); err != nil {
		return out, err
	}
	return sv1.SkillChangeResp{Applied: true, Revision: item.entry.Revision, Path: "files/" + filename}, nil
}

func writeSkillExport(dir *os.Root, path string, data []byte) (retErr error) {
	temp := "." + newID("hhub-export")
	defer func() {
		if retErr != nil {
			if err := dir.Remove(temp); err != nil && !errors.Is(err, os.ErrNotExist) {
				retErr = errors.Join(retErr, err)
			}
		}
	}()
	if err := dir.WriteFile(temp, data, 0o644); err != nil {
		return workspaceIO(err)
	}
	if err := dir.Rename(temp, path); err != nil {
		return workspaceIO(err)
	}
	return nil
}
