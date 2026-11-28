package svc

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
)

const skillProjectionTopic = "project-skill"

func projectSelectedSkill(ctx context.Context, tx *sql.Tx, space skillSpace, name string) error {
	payload, err := json.Marshal(struct{ Name string }{Name: name})
	if err != nil {
		return fmt.Errorf("encode skill projection intent: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO fsm.outbox(kind,machine_id,topic,payload)
        VALUES ('space',$1,$2,$3)`, space.id, skillProjectionTopic, payload); err != nil {
		return fmt.Errorf("queue skill projection: %w", err)
	}
	return nil
}

func applySkillProjection(s *Server, ctx context.Context, e fsm.OutEffect) error {
	var payload struct{ Name string }
	if err := json.Unmarshal(e.Payload, &payload); err != nil {
		return fmt.Errorf("decode skill projection intent: %w", err)
	}
	if !sv1.ValidSkillName(payload.Name) {
		return fileRefusal("err.skill-format")
	}
	skillWrites.Lock()
	defer skillWrites.Unlock()
	if _, err := getSpaceAny(ctx, s.db, e.MachineID); err != nil {
		if herrors.CodeOf(err) == herrors.CodeNotFound {
			return nil
		}
		return err
	}
	dir := filepath.Join(s.deps.Storage.Projections.Path, workspaceStorage, e.MachineID)
	return syncSkillProjection(ctx, s.db, skillSpace{id: e.MachineID, dir: dir}, payload.Name)
}

func changeSkillOnce(ctx context.Context, tx *sql.Tx, space skillSpace, req sv1.SkillChangeReq) (sv1.SkillChangeResp, error) {
	var out sv1.SkillChangeResp
	digest, err := changeDigest(req.SkillEdit)
	if err != nil {
		return out, err
	}
	previous, found, err := readSkillReceipt(ctx, tx, space.id, req.Key)
	if err != nil {
		return out, err
	}
	if found {
		if previous.digest != digest {
			return out, herrors.ErrStale
		}
		return previous.out, nil
	}
	out, err = changeOwnSkill(ctx, tx, space, req)
	if err != nil || !out.Applied {
		return out, err
	}
	if err := saveSkillReceipt(ctx, tx, space.id, req.Key, skillReceipt{digest: digest, out: out}); err != nil {
		return out, err
	}
	return out, nil
}

type skillReceipt struct {
	digest string
	out    sv1.SkillChangeResp
}

func changeDigest(change sv1.SkillEdit) (string, error) {
	wire, err := json.Marshal(change)
	if err != nil {
		return "", fmt.Errorf("encode skill mutation: %w", err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(wire)), nil
}

func readSkillReceipt(ctx context.Context, tx *sql.Tx, space, key string) (skillReceipt, bool, error) {
	var item skillReceipt
	var body []byte
	err := tx.QueryRowContext(ctx, `SELECT digest,response FROM skill_change_receipts WHERE space=$1 AND key=$2`, space, key).Scan(&item.digest, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return item, false, nil
	}
	if err != nil {
		return item, false, fmt.Errorf("read skill mutation receipt: %w", err)
	}
	if err := json.Unmarshal(body, &item.out); err != nil {
		return item, false, fmt.Errorf("decode skill mutation receipt: %w", err)
	}
	return item, true, nil
}

func saveSkillReceipt(ctx context.Context, tx *sql.Tx, space, key string, receipt skillReceipt) error {
	body, err := json.Marshal(receipt.out)
	if err != nil {
		return fmt.Errorf("encode skill mutation receipt: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO skill_change_receipts(space,key,digest,response)
        VALUES ($1,$2,$3,$4)`, space, key, receipt.digest, body); err != nil {
		return fmt.Errorf("record skill mutation receipt: %w", err)
	}
	return nil
}
