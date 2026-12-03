package svc

import (
	"context"
	"database/sql"
	"fmt"
	"time"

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
	req := fsm.Request{ID: f.binding.Request, Event: "submit", Actor: actorOf(ctx), At: now, DeadlineLimit: time.Unix(f.expires, 0)}
	if err := connectorFormMachine.Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, change fsm.Change) error {
		res, err := tx.ExecContext(ctx, `UPDATE connector_forms SET sealed=?2
			WHERE request=?1 AND expires_at>?3`, change.ID, sealed, now.Unix())
		return connectorFormWrite(res, err)
	}); err != nil {
		return fmt.Errorf("submit credential intake: %w", err)
	}
	return nil
}

func clearConnectorIntake(ctx context.Context, tx *sql.Tx, change fsm.Change) error {
	res, err := tx.ExecContext(ctx, `UPDATE connector_forms SET sealed=NULL,browser_ticket=NULL,
		oauth_login=NULL,oauth_state_hash=NULL WHERE request=?1`, change.ID)
	return connectorFormWrite(res, err)
}

func closeConnectorForm(ctx context.Context, tx *sql.Tx, f connectorForm, now time.Time) error {
	if f.state == "rejected" || f.state == "expired" {
		return nil
	}
	req := fsm.Request{ID: f.binding.Request, Event: "close", Actor: actorOf(ctx), At: now}
	if err := connectorFormMachine.Transition(ctx, tx, req, clearConnectorIntake); err != nil {
		return fmt.Errorf("close credential intake: %w", err)
	}
	return nil
}
