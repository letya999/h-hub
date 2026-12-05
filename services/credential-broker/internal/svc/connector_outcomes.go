package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

var connectorIssueMachine = mustConnectorMachine(fsm.Spec{
	Kind: "connector-issue", SQLite: true, Final: []string{"observed"}, LongLived: []string{"uncertain"},
	Deadlines: map[string]fsm.Deadline{"awaiting-outcome": {Event: "expire", Actor: "broker", TTL: leaseTTL}},
	Edges: []fsm.Edge{
		{From: "awaiting-outcome", Event: "report", To: "observed"},
		{From: "awaiting-outcome", Event: "unknown", To: "uncertain"},
		{From: "awaiting-outcome", Event: "expire", To: "uncertain"},
		{From: "uncertain", Event: "report", To: "observed"},
	},
})

func (s *Server) settleConnectorUse(ctx context.Context, r cv1.ConnectorOutcomeReq) (cv1.RevokeResp, error) {
	if !cv1.ValidConnectorRequest(r.Decision) || r.Result != cv1.ConnectorSucceeded && !r.Result.IsVerification() {
		return cv1.RevokeResp{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	actor, now := actorOf(ctx), s.deps.Now()
	err := store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error {
		return observeConnectorOutcome(ctx, tx, r, actor, now)
	})
	if err != nil {
		return cv1.RevokeResp{}, fmt.Errorf("commit connector outcome: %w", err)
	}
	return cv1.RevokeResp{OK: true}, nil
}

func observeConnectorOutcome(ctx context.Context, tx *sql.Tx, r cv1.ConnectorOutcomeReq, actor string, at time.Time) error {
	var exists bool
	var mode string
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM outcomes WHERE decision=?1
		AND COALESCE(NULLIF(verification,''),result)=?3),mode
		FROM issue_decisions WHERE id=?1 AND consumer=?2`, r.Decision, actor, r.Result).Scan(&exists, &mode)
	if errors.Is(err, sql.ErrNoRows) {
		return herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if err != nil {
		return fmt.Errorf("find connector issuance receipt: %w", err)
	}
	if !validConnectorOutcomeMode(r.Result, mode) {
		return herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if exists {
		return nil
	}
	return settleConnectorOutcome(ctx, tx, r, at)
}

func validConnectorOutcomeMode(result cv1.ConnectorOutcome, mode string) bool {
	switch result {
	case cv1.ConnectorConfirmed, cv1.ConnectorAuthenticated:
		return mode == "verify"
	case cv1.ConnectorSucceeded:
		return mode == "call"
	default:
		return true
	}
}

func settleConnectorOutcome(ctx context.Context, tx *sql.Tx, r cv1.ConnectorOutcomeReq, at time.Time) error {
	event := "report"
	if r.Result == cv1.ConnectorUncertain {
		event = "unknown"
	}
	req := fsm.Request{ID: r.Decision, Event: event, Actor: actorOf(ctx), At: at}
	if err := connectorIssueMachine.Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, ch fsm.Change) error {
		return recordConnectorOutcome(ctx, tx, ch, r.Result, at)
	}); err != nil {
		return fmt.Errorf("transition connector outcome: %w", err)
	}
	return nil
}

func recordConnectorOutcome(ctx context.Context, tx *sql.Tx, ch fsm.Change, result cv1.ConnectorOutcome, at time.Time) error {
	var detail cv1.ConnectorOutcome
	switch result {
	case cv1.ConnectorAuthenticated, cv1.ConnectorConfirmed:
		result, detail = cv1.ConnectorSucceeded, result
	case cv1.ConnectorUnavailable, cv1.ConnectorReviewRequired, cv1.ConnectorNeedsField, cv1.ConnectorInsufficientRights:
		result, detail = cv1.ConnectorRejected, result
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO outcomes(decision,result,actor,observed_at,verification) VALUES(?1,?2,?3,?4,?5)`,
		ch.ID, result, ch.Actor, at.Unix(), detail); err != nil {
		return fmt.Errorf("record connector outcome event: %w", err)
	}
	return nil
}

func (s *Server) sweepConnectorOutcomes(ctx context.Context) error {
	now := s.deps.Now()
	_, err := connectorIssueMachine.Sweep(ctx, s.db, now, 16, func(ctx context.Context, tx *sql.Tx, ch fsm.Change) error {
		if err := audit(ctx, tx, auditEvent{actor: ch.Actor, event: "connector-lease-expired", ref: ch.ID}); err != nil {
			return err
		}
		return recordConnectorOutcome(ctx, tx, ch, cv1.ConnectorUncertain, now)
	})
	if err != nil {
		return fmt.Errorf("expire unobserved connector outcomes: %w", err)
	}
	return nil
}
