package svc

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
)

var connectorFormMachine = newConnectorFormMachine()

func newConnectorFormMachine() *fsm.Machine {
	expire := fsm.Deadline{Event: "expire", Actor: "broker", TTL: 10 * time.Minute}
	m, err := fsm.New(fsm.Spec{
		Kind: "connector-form", SQLite: true, Final: []string{"expired", "rejected"}, LongLived: []string{"ready"},
		Edges: []fsm.Edge{
			{From: "open", Event: "submit", To: "pending"},
			{From: "pending", Event: "verify", To: "ready"},
			{From: "open", Event: "expire", To: "expired"},
			{From: "pending", Event: "expire", To: "expired"},
			{From: "open", Event: "close", To: "rejected"},
			{From: "pending", Event: "close", To: "rejected"},
			{From: "ready", Event: "close", To: "rejected"},
		},
		Deadlines: map[string]fsm.Deadline{"open": expire, "pending": expire},
	})
	if err != nil {
		panic(err)
	}
	return m
}

func submitConnectorFormTx(ctx context.Context, tx *sql.Tx, f connectorForm, sealed []byte, now time.Time) error {
	return submitConnectorIntake(ctx, tx, f, now, func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
		return recordConnectorAccount(ctx, tx, f, sealed)
	})
}

func submitConnectorIntake(ctx context.Context, tx *sql.Tx, f connectorForm, now time.Time, apply fsm.Hook) error {
	if f.expires <= now.Unix() {
		return herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	req := fsm.Request{ID: f.binding.Request, Event: "submit", Actor: actorOf(ctx), At: now, DeadlineLimit: time.Unix(f.expires, 0)}
	if err := connectorFormMachine.Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, change fsm.Change) error {
		res, err := tx.ExecContext(ctx, "UPDATE connector_forms SET form_key=NULL WHERE request=?1", change.ID)
		if err := connectorFormWrite(res, err); err != nil {
			return err
		}
		return apply(ctx, tx, change)
	}); err != nil {
		return fmt.Errorf("submit credential intake: %w", err)
	}
	return nil
}

func clearConnectorIntake(ctx context.Context, tx *sql.Tx, change fsm.Change) error {
	res, err := tx.ExecContext(ctx, `UPDATE connector_forms SET browser_ticket=NULL,
		oauth_login=NULL,oauth_state_hash=NULL,form_key=NULL WHERE request=?1`, change.ID)
	if err := connectorFormWrite(res, err); err != nil {
		return err
	}
	return revokeConnectorBinding(ctx, tx, change)
}

func closeConnectorForm(ctx context.Context, tx *sql.Tx, f connectorForm, now time.Time) error {
	return closeConnectorFormAs(ctx, tx, f, now, actorOf(ctx))
}

func closeConnectorFormAs(ctx context.Context, tx *sql.Tx, f connectorForm, now time.Time, actor string) error {
	if f.state == "rejected" || f.state == "expired" {
		return nil
	}
	req := fsm.Request{ID: f.binding.Request, Event: "close", Actor: actor, At: now}
	if err := connectorFormMachine.Transition(ctx, tx, req, clearConnectorIntake); err != nil {
		return fmt.Errorf("close credential intake: %w", err)
	}
	return nil
}
