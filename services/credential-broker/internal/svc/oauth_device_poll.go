package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

func (s connectorDeviceOps) pollDeviceAuthorizations(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.pollDeviceAuthorization(ctx); err != nil && ctx.Err() == nil {
				s.l.Error(ctx, "process connector device authorization", err)
			}
		}
	}
}

func (s connectorDeviceOps) pollDeviceAuthorization(ctx context.Context) error {
	f, err := s.claimDevicePoll(ctx)
	if err != nil || f.binding.Request == "" {
		return err
	}
	login, err := s.openDeviceLogin(f)
	if err != nil {
		return errors.Join(err, s.failOAuth(ctx, f))
	}
	now := s.deps.Now().Unix()
	if login.ExpiresAt <= now {
		return s.storeDevicePoll(ctx, f, login, 0)
	}
	resp, err := s.callDeviceProvider(ctx, login, "device-poll")
	return s.settleDevicePoll(ctx, f, login, resp, err)
}

func (s connectorDeviceOps) settleDevicePoll(ctx context.Context, f connectorForm, login deviceLogin, resp ev1.OAuthProviderResp, err error) error {
	now := s.deps.Now().Unix()
	if login.ExpiresAt <= now || resp.Outcome == "expired_token" {
		login.ExpiresAt = now
		return s.storeDevicePoll(ctx, f, login, 0)
	}
	if err != nil {
		return s.markOAuthUncertain(ctx, f)
	}
	if resp.Outcome == "access_denied" {
		return s.failOAuth(ctx, f)
	}
	if resp.Token != nil {
		credential := oauthCredential{ClientID: login.Profile.ClientID, Token: *resp.Token, ExpiresAt: now + resp.Token.ExpiresIn}
		return s.saveOAuthCredential(ctx, f, credential)
	}
	switch resp.Outcome {
	case "authorization_pending":
	case "slow_down":
		login.Grant.Interval += 5
	default:
		return s.markOAuthUncertain(ctx, f)
	}
	return s.storeDevicePoll(ctx, f, login, min(login.ExpiresAt, now+login.Grant.Interval))
}

func (s connectorDeviceOps) claimDevicePoll(ctx context.Context) (connectorForm, error) {
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) (connectorForm, error) { //nolint:wrapcheck // preserve the durable claim result
		var id, state string
		now := s.deps.Now()
		err := tx.QueryRowContext(ctx, `SELECT f.request,o.state FROM connector_forms f
			JOIN fsm_machines m ON m.kind='connector-form' AND m.id=f.request AND m.state='open'
			JOIN fsm_machines o ON o.kind='connector-oauth' AND o.id=f.request AND o.state IN ('waiting','polling')
			WHERE f.device_next_poll<=?1 AND f.expires_at>?1 ORDER BY f.device_next_poll LIMIT 1`,
			now.Unix()).Scan(&id, &state)
		if errors.Is(err, sql.ErrNoRows) {
			return connectorForm{}, nil
		}
		if err != nil {
			return connectorForm{}, fmt.Errorf("find due connector device authorization: %w", err)
		}
		f, err := readConnectorForm(ctx, tx, id)
		if err != nil {
			return f, err
		}
		if state == "polling" {
			return connectorForm{}, markOAuthUncertainTx(ctx, tx, f, now)
		}
		return f, oauthMachine.Transition(ctx, tx, oauthRequest(f, "poll-device", "broker", now),
			func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
				// A lost process waits past its bounded call before another poll.
				return connectorFormWrite(tx.ExecContext(ctx, "UPDATE connector_forms SET device_next_poll=?2 WHERE request=?1",
					id, now.Add(deviceCallTimeout+5*time.Second).Unix()))
			})
	})
}

func (s connectorDeviceOps) storeDevicePoll(ctx context.Context, f connectorForm, login deviceLogin, due int64) error {
	blob, err := s.sealOAuth(deviceSealPurpose, f.binding.Request, login)
	if err != nil {
		return err
	}
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // preserve the checked transition
		now := s.deps.Now()
		return oauthMachine.Transition(ctx, tx, oauthRequest(f, "continue-device", "broker", now),
			func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
				return connectorFormWrite(tx.ExecContext(ctx, `UPDATE connector_forms SET device_login=?2,device_next_poll=NULLIF(?3,0)
					WHERE request=?1 AND expires_at>?4 AND attempt_revision=?5 AND EXISTS (
						SELECT 1 FROM fsm_machines WHERE kind='connector-form' AND id=?1 AND state='open')`,
					f.binding.Request, blob, due, now.Unix(), f.revision))
			})
	})
}
