package svc

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func changeSkillOnce(ctx context.Context, tx *sql.Tx, space skillSpace, req thv1.SkillChangeReq) (thv1.SkillChangeResp, error) {
	var out thv1.SkillChangeResp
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
	out    thv1.SkillChangeResp
}

func changeDigest(change thv1.SkillEdit) (string, error) {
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
