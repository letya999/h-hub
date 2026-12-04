package svc

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
)

var connectorFormMachine = newConnectorFormMachine()

func newConnectorFormMachine() *fsm.Machine {
	expire := fsm.Deadline{Event: "expire", Actor: "broker", TTL: 10 * time.Minute}
	spec := fsm.Spec{
		Kind: "connector-form", SQLite: true, Final: []string{"expired", "rejected"}, LongLived: []string{"ready"},
		Edges: []fsm.Edge{
			{From: "unpaired", Event: "compare", To: "pairing"},
			{From: "pairing", Event: "confirm", To: "open"},
			{From: "pairing", Event: "block", To: "pair-blocked"},
			{From: "open", Event: "submit", To: "pending"},
			{From: "pending", Event: "verify", To: "ready"},
			{From: "pending", Event: "needs-field", To: "open"},
			{From: "pending", Event: "unknown", To: cv1.FormAwaitingDecision},
			{From: "open", Event: "unknown", To: cv1.FormAwaitingDecision},
			{From: cv1.FormAwaitingDecision, Event: "retry-verification", To: "pending"},
			{From: cv1.FormAwaitingDecision, Event: "retry-sign-in", To: "open"},
			{From: "ready", Event: "close", To: "rejected"},
		},
		Deadlines: map[string]fsm.Deadline{"unpaired": expire, "pairing": expire, "pair-blocked": expire, "open": expire, "pending": expire, cv1.FormAwaitingDecision: expire},
	}
	for state := range spec.Deadlines {
		spec.Edges = append(spec.Edges, fsm.Edge{From: state, Event: "expire", To: "expired"}, fsm.Edge{From: state, Event: "close", To: "rejected"})
	}
	m, err := fsm.New(spec)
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
		res, err := tx.ExecContext(ctx, `UPDATE connector_forms SET form_key=NULL,device_login=NULL,device_next_poll=NULL,
			needed_field='',received_fields='',verification_reason='' WHERE request=?1 AND attempt_revision=?2`, change.ID, f.revision)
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
	res, err := tx.ExecContext(ctx, `UPDATE connector_forms SET browser_ticket=NULL,browser_session=NULL,
		oauth_login=NULL,oauth_state_hash=NULL,form_key=NULL,device_login=NULL,device_next_poll=NULL,
		needed_field='',received_fields='' WHERE request=?1`, change.ID)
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
