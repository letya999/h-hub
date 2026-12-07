package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

var connectorFormMachine = newConnectorFormMachine()

const connectorCorrectionState = "correction"

func newConnectorFormMachine() *fsm.Machine {
	expire := fsm.Deadline{Event: "expire", Actor: "broker", TTL: 10 * time.Minute}
	spec := fsm.Spec{
		Kind: "connector-form", SQLite: true, Final: []string{"expired", "rejected"}, LongLived: []string{"ready"},
		Edges: []fsm.Edge{
			{From: "unpaired", Event: "compare", To: "pairing"},
			{From: "pairing", Event: "confirm", To: "open"},
			{From: "pairing", Event: "block", To: "pair-blocked"},
			{From: "open", Event: "submit", To: "pending"},
			{From: connectorCorrectionState, Event: "submit", To: "pending"},
			{From: "open", Event: "renew-device", To: "open"},
			{From: "pending", Event: "verify", To: "ready"},
			{From: "pending", Event: "needs-field", To: connectorCorrectionState},
			{From: "pending", Event: "unknown", To: cv1.FormAwaitingDecision},
			{From: "open", Event: "unknown", To: cv1.FormAwaitingDecision},
			{From: cv1.FormAwaitingDecision, Event: "retry-verification", To: "pending"},
			{From: cv1.FormAwaitingDecision, Event: "retry-sign-in", To: "open"},
			{From: "ready", Event: "close", To: "rejected"},
		},
		Deadlines: map[string]fsm.Deadline{"unpaired": expire, "pairing": expire, "pair-blocked": expire, "open": expire, connectorCorrectionState: expire, "pending": expire, cv1.FormAwaitingDecision: expire},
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

func submitSetupOrigin(s connectorFormOps, ctx context.Context, f connectorForm, r cv1.SubmitConnectorFormReq) (cv1.ConnectorFormState, error) {
	var out cv1.ConnectorFormState
	if r.ExternalRef+r.AccountRef != "" {
		return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	fields, err := s.openFormFields(f, r.Ciphertext)
	if err != nil {
		return out, err
	}
	origin, err := cv1.ConfiguredOrigin(fields[cv1.FormOriginField], f.definition.OriginSuffix)
	if err != nil || len(fields) != 1 {
		return out, fmt.Errorf("read configured origin: %w", herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("field", "HTTPS origin"))
	}
	f.definition.SetupOrigin = origin
	definition, err := json.Marshal(f.definition)
	if err != nil {
		return out, fmt.Errorf("encode configured origin: %w", err)
	}
	err = store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error {
		return submitConnectorIntake(ctx, tx, f, s.deps.Now(), func(ctx context.Context, tx *sql.Tx, change fsm.Change) error {
			return connectorFormWrite(tx.ExecContext(ctx, `UPDATE connector_forms SET form_definition=?2 WHERE request=?1`, change.ID, string(definition)))
		})
	})
	if err != nil {
		return out, fmt.Errorf("record configured origin: %w", err)
	}
	return cv1.ConnectorFormState{State: "pending", Revision: f.revision}, nil
}

func submitConnectorIntake(ctx context.Context, tx *sql.Tx, f connectorForm, now time.Time, apply fsm.Hook) error {
	if f.expires <= now.Unix() {
		return herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	req := fsm.Request{ID: f.binding.Request, Event: "submit", Actor: actorOf(ctx), At: now, DeadlineLimit: time.Unix(f.expires, 0)}
	if err := connectorFormMachine.Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, change fsm.Change) error {
		if len(f.oauthProfile) == 0 {
			if err := submitPasteAttempt(ctx, tx, f, now); err != nil {
				return err
			}
		}
		if err := saveIntakeKey(ctx, tx, change.ID, nil); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE connector_forms SET needed_field='',received_fields='',verification_reason=''
			WHERE request=?1 AND attempt_revision=?2`, change.ID, f.revision)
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
	f, err := readConnectorForm(ctx, tx, change.ID)
	if err != nil {
		return err
	}
	if err := cancelIntakeAttempt(ctx, tx, f.attempt); err != nil {
		return err
	}
	if err := finishIntakeBrowser(ctx, tx, change.ID, nil); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE connector_forms SET needed_field='',received_fields='' WHERE request=?1`, change.ID)
	if err := connectorFormWrite(res, err); err != nil {
		return err
	}
	return revokeConnectorBinding(ctx, tx, change)
}

func saveIntakeKey(ctx context.Context, tx *sql.Tx, request string, key []byte) error {
	return connectorFormWrite(tx.ExecContext(ctx, "UPDATE connector_intake SET form_key=?2 WHERE request=?1", request, key))
}

func finishIntakeBrowser(ctx context.Context, tx *sql.Tx, request string, receipt []byte) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM connector_intake WHERE request=?1", request); err != nil {
		return fmt.Errorf("erase transient credential intake: %w", err)
	}
	return connectorFormWrite(tx.ExecContext(ctx, "UPDATE connector_forms SET browser_receipt=?2 WHERE request=?1", request, receipt))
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
