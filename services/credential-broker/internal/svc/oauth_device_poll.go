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
	s.intake.Run(ctx, s.deps.Now, func(ctx context.Context) (time.Time, error) {
		if err := s.pollDeviceAuthorization(ctx); err != nil {
			return time.Time{}, err
		}
		return sqliteWorkTime(ctx, s.db, "SELECT min(d.next_poll) "+deviceSchedule, s.deps.Now().Unix())
	}, func(err error) { s.l.Error(ctx, "connector device schedule", err) })
}

func (s connectorDeviceOps) pollDeviceAuthorization(ctx context.Context) error {
	f, err := s.claimDevicePoll(ctx)
	if err != nil || f.binding.Request == "" {
		return err
	}
	defer s.intake.Signal()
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

const deviceSchedule = `FROM connector_device_attempts d
	JOIN connector_intake i ON i.request=d.request AND i.method='device'
	JOIN fsm_machines m ON m.kind='connector-form' AND m.id=i.request AND m.state='open'
	JOIN fsm_machines o ON o.kind='connector-intake-device' AND o.id=d.id AND o.state IN ('waiting','polling')
	WHERE i.expires_at>?1 AND d.next_poll IS NOT NULL`

func (s connectorDeviceOps) claimDevicePoll(ctx context.Context) (connectorForm, error) {
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) (connectorForm, error) { //nolint:wrapcheck // preserve the durable claim result
		var id, state string
		now := s.deps.Now()
		err := tx.QueryRowContext(ctx, `SELECT i.request,o.state `+deviceSchedule+` AND d.next_poll<=?1 ORDER BY d.next_poll LIMIT 1`,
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
		return f, claimOAuthEffect(ctx, tx, intakeProtocols["device"].machine, intakeRequest(f, "poll", "broker", now),
			func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
				// A lost process waits past its bounded call before another poll.
				return connectorFormWrite(tx.ExecContext(ctx, "UPDATE connector_device_attempts SET next_poll=?2 WHERE id=?1",
					f.attempt.id, now.Add(deviceCallTimeout+5*time.Second).Unix()))
			})
	})
}

func (s connectorDeviceOps) storeDevicePoll(ctx context.Context, f connectorForm, login deviceLogin, due int64) error {
	blob, err := s.sealOAuth(deviceSealPurpose, f.attempt.id, login)
	if err != nil {
		return err
	}
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // preserve the checked transition
		now := s.deps.Now()
		return f.attempt.transition(ctx, tx, intakeRequest(f, "wait", "broker", now),
			func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
				return connectorFormWrite(tx.ExecContext(ctx, `UPDATE connector_device_attempts SET login=?2,next_poll=NULLIF(?3,0)
					WHERE id=?1 AND EXISTS (SELECT 1 FROM connector_intake i
						WHERE i.request=connector_device_attempts.request AND i.expires_at>?4)`,
					f.attempt.id, blob, due, now.Unix()))
			})
	})
}
