package svc

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

const uncertainOAuthReason = "oauth-uncertain"

func markOAuthUncertainTx(ctx context.Context, tx *sql.Tx, f connectorForm, now time.Time) error {
	if err := f.attempt.transition(ctx, tx, intakeRequest(f, "unknown", "broker", now), nil); err != nil {
		return fmt.Errorf("park unknown OAuth effect: %w", err)
	}
	req := fsm.Request{ID: f.binding.Request, Event: "unknown", Actor: "broker", At: now, DeadlineLimit: time.Unix(f.expires, 0)}
	if err := connectorFormMachine.Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
		if err := clearProviderAttempt(ctx, tx, f.attempt); err != nil {
			return err
		}
		return connectorFormWrite(tx.ExecContext(ctx, `UPDATE connector_forms SET verification_reason=?3 WHERE request=?1 AND attempt_revision=?2`,
			req.ID, f.revision, uncertainOAuthReason))
	}); err != nil {
		return fmt.Errorf("await an OAuth intake decision: %w", err)
	}
	return nil
}

func retryBrowserIntake(s connectorFormOps, ctx context.Context, r cv1.SubmitConnectorFormReq) (cv1.ConnectorFormState, error) {
	var out cv1.ConnectorFormState
	if r.Cancel || r.RetryLaunch || len(r.Ciphertext) != 0 || r.AccountRef+r.ExternalRef != "" || r.ConfirmRecipient {
		return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) (cv1.ConnectorFormState, error) { //nolint:wrapcheck // preserve browser refusal
		f, err := readConnectorForm(ctx, tx, r.Request)
		if err != nil && herrors.CodeOf(err) != herrors.CodeNotFound {
			return out, err
		}
		now := s.deps.Now()
		if f.state != cv1.FormAwaitingDecision || f.revision != r.Revision || f.expires <= now.Unix() || !s.verifyFormProof(r, f) {
			return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		return resumeConnectorIntake(ctx, tx, f, now)
	})
}

func resumeConnectorIntake(ctx context.Context, tx *sql.Tx, f connectorForm, now time.Time) (cv1.ConnectorFormState, error) {
	event, next := "retry-verification", "pending"
	switch f.reason {
	case string(cv1.ConnectorUncertain):
		if f.version.id == "" {
			return cv1.ConnectorFormState{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		if f.attempt.method == "paste" {
			req := fsm.Request{Event: "retry", Actor: actorOf(ctx), At: now, DeadlineLimit: time.Unix(f.expires, 0)}
			if err := f.attempt.transition(ctx, tx, req, nil); err != nil {
				return cv1.ConnectorFormState{}, err
			}
		}
	case uncertainOAuthReason:
		event, next = "retry-sign-in", "open"
		if err := replaceIntakeAttempt(ctx, tx, f); err != nil {
			return cv1.ConnectorFormState{}, fmt.Errorf("reset unknown OAuth login: %w", err)
		}
	default:
		return cv1.ConnectorFormState{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	req := fsm.Request{ID: f.binding.Request, Event: event, Actor: actorOf(ctx), At: now, DeadlineLimit: time.Unix(f.expires, 0)}
	if err := connectorFormMachine.Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
		return connectorFormWrite(tx.ExecContext(ctx, `UPDATE connector_forms SET verification_reason='',
			oauth_return_hash=NULL,oauth_return_proof=NULL,attempt_revision=attempt_revision+1
			WHERE request=?1 AND attempt_revision=?2`, req.ID, f.revision))
	}); err != nil {
		return cv1.ConnectorFormState{}, fmt.Errorf("open a fresh credential intake revision: %w", err)
	}
	return cv1.ConnectorFormState{State: next, Revision: f.revision + 1}, nil
}
