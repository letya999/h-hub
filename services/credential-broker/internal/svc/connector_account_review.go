package svc

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"fmt"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

func firstAccountReview(f connectorForm, now time.Time) *cv1.FirstAccountReview {
	if f.state != "ready" || f.loopback || f.definition.PriorAccount != "" || f.expires <= now.Unix() ||
		f.version.id == "" || !providerAccountDigest.MatchString(f.version.providerAccount) {
		return nil
	}
	label := f.version.providerLabel
	if label == "" {
		label = "#" + f.version.providerAccount[:12]
	}
	hash := sha256.Sum256([]byte("connector first account v1\x00" + f.binding.Request + "\x00" + f.version.id))
	return &cv1.FirstAccountReview{ID: base64.RawURLEncoding.EncodeToString(hash[:16]), Label: label, ExpiresAt: f.expires}
}

func rejectConnectorAccount(ctx context.Context, s connectorFormOps, r cv1.RejectConnectorAccountReq) (cv1.ConnectorFormState, error) {
	err := store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error {
		f, err := readConnectorForm(ctx, tx, r.Request)
		if err != nil && herrors.CodeOf(err) != herrors.CodeNotFound {
			return err
		}
		now := s.deps.Now()
		if !f.permitsFirstAccountRejection(r, now) {
			return herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		if err := closeConnectorForm(ctx, tx, f, now); err != nil {
			return err
		}
		return eraseRejectedFirstAccount(ctx, tx, f, now)
	})
	if err != nil {
		return cv1.ConnectorFormState{}, fmt.Errorf("reject verified connector account: %w", err)
	}
	return cv1.ConnectorFormState{State: "rejected"}, nil
}

func (f connectorForm) permitsFirstAccountRejection(r cv1.RejectConnectorAccountReq, now time.Time) bool {
	review := firstAccountReview(f, now)
	return review != nil && review.ID == r.Review && r.Principal.Valid() && f.principal == r.Principal && f.binding.Owner == r.Owner && f.binding.Space == r.Space
}

func eraseRejectedFirstAccount(ctx context.Context, tx *sql.Tx, f connectorForm, now time.Time) error {
	if f.version.sealContext != f.binding.Request {
		return nil
	}
	var shared bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM connector_bindings b
		JOIN fsm_machines m ON m.kind='credential-binding' AND m.id=b.request
		WHERE b.account=?1 AND m.state IN ('pending','active'))`, f.version.account).Scan(&shared)
	if err != nil {
		return fmt.Errorf("check bindings sharing the rejected account: %w", err)
	}
	if shared {
		return nil
	}
	res, err := tx.ExecContext(ctx, `UPDATE connector_accounts SET active_version=NULL WHERE id=?1 AND active_version=?2`, f.version.account, f.version.id)
	if err := connectorFormWrite(res, err); err != nil {
		return err
	}
	req := fsm.Request{ID: f.version.id, Event: "reject-account", Actor: actorOf(ctx), At: now}
	if err := credentialVersionMachine.Transition(ctx, tx, req, eraseConnectorDraft); err != nil {
		return fmt.Errorf("discard rejected account version: %w", err)
	}
	return nil
}
