package svc

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/log"
)

const (
	skillProjectionTopic = "project-skill"
	skillProjectionKind  = "space"
)

func projectSelectedSkill(ctx context.Context, tx *sql.Tx, space skillSpace, name string) error {
	payload, err := json.Marshal(struct{ Name string }{Name: name})
	if err != nil {
		return fmt.Errorf("encode skill projection intent: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO fsm.outbox(kind,machine_id,topic,payload)
        VALUES ($1,$2,$3,$4)`, skillProjectionKind, space.id, skillProjectionTopic, payload); err != nil {
		return fmt.Errorf("queue skill projection: %w", err)
	}
	return nil
}

func applySkillProjection(s *Server, ctx context.Context, e fsm.OutEffect) error {
	if e.Topic != skillProjectionTopic {
		return fmt.Errorf("unexpected registry effect %q", e.Topic)
	}
	var payload struct{ Name string }
	if err := json.Unmarshal(e.Payload, &payload); err != nil {
		return fmt.Errorf("decode skill projection intent: %w", err)
	}
	if !thv1.ValidSkillName(payload.Name) {
		return fileRefusal("err.skill-format")
	}
	skillWrites.Lock()
	defer skillWrites.Unlock()
	var active bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM skill_imports
	    WHERE space=$1 AND sources <> 'false'::jsonb)`, e.MachineID).Scan(&active); err != nil {
		return fmt.Errorf("find skill space for effect: %w", err)
	}
	if !active {
		return nil
	}
	root, err := openRegistrySkills(s, e.MachineID)
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // directory handle
	return syncSkillProjection(ctx, s.db, e.MachineID, payload.Name, root)
}

func registryPublicationLoop(s *Server, ctx context.Context, l *log.L) {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			registryPublicationPass(s, ctx, l)
		}
	}
}

func registryPublicationPass(s *Server, ctx context.Context, l *log.L) {
	effects, err := fsm.DueEffectsKind(ctx, s.db, skillProjectionKind, s.deps.Now(), 32)
	if err != nil {
		l.Error(ctx, "registry outbox read", err)
		return
	}
	for _, effect := range effects {
		if err := applySkillProjection(s, ctx, effect); err != nil {
			l.Error(ctx, "skill projection effect", err)
			if err := fsm.DeferEffect(ctx, s.db, "fsm", effect.Seq, s.deps.Now().Add(time.Second)); err != nil {
				l.Error(ctx, "skill projection defer", err)
			}
			continue
		}
		if err := fsm.MarkDone(ctx, s.db, "fsm", effect.Seq); err != nil {
			l.Error(ctx, "skill projection done", err)
		}
	}
}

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
