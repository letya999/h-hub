package svc

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/letya999/h-hub/shared/clock"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
)

type intakeAttempt struct {
	id, method string
}

type intakeProtocol struct {
	table, initial string
	machine        *fsm.Machine
}

var intakeProtocols = map[string]intakeProtocol{
	"paste": {"connector_paste_attempts", "input", newIntakeMachine("connector-intake-paste",
		[]fsm.Edge{
			{From: "input", Event: "submit", To: "submitted"},
			{From: "submitted", Event: "unknown", To: "uncertain"},
			{From: "uncertain", Event: "retry", To: "submitted"},
			{From: "submitted", Event: "finish", To: "complete"},
		})},
	"authorization-code": {"connector_code_attempts", "initial", newIntakeMachine("connector-intake-code",
		[]fsm.Edge{
			{From: "initial", Event: "register", To: "registering"},
			{From: "registering", Event: "registered", To: "waiting"},
			{From: "waiting", Event: "callback", To: "exchanging"},
			{From: "exchanging", Event: "unknown", To: "uncertain"},
			{From: "exchanging", Event: "finish", To: "complete"},
		})},
	"device": {"connector_device_attempts", "initial", newIntakeMachine("connector-intake-device",
		[]fsm.Edge{
			{From: "initial", Event: "register", To: "registering"},
			{From: "registering", Event: "registered", To: "waiting"},
			{From: "waiting", Event: "poll", To: "polling"},
			{From: "polling", Event: "wait", To: "waiting"},
			{From: "polling", Event: "unknown", To: "uncertain"},
			{From: "polling", Event: "finish", To: "complete"},
		})},
}

func newIntakeMachine(kind string, edges []fsm.Edge) *fsm.Machine {
	spec := fsm.Spec{Kind: kind, SQLite: true, Final: []string{"complete", "cancelled", "expired"},
		Edges: edges, Deadlines: map[string]fsm.Deadline{}}
	for _, edge := range edges {
		actor := "broker"
		switch edge.From {
		case "input", "initial", "waiting", "uncertain":
			actor = "owner"
		}
		spec.Deadlines[edge.From] = fsm.Deadline{Event: "expire", Actor: actor, TTL: 10 * time.Minute}
		if edge.To == "uncertain" {
			spec.Deadlines[edge.To] = fsm.Deadline{Event: "expire", Actor: "owner", TTL: 10 * time.Minute}
		}
	}
	for state := range spec.Deadlines {
		spec.Edges = append(spec.Edges, fsm.Edge{From: state, Event: "expire", To: "expired"},
			fsm.Edge{From: state, Event: "cancel", To: "cancelled"})
	}
	machine, err := fsm.New(spec)
	if err != nil {
		panic(fmt.Sprintf("credential intake machine %s: %+v", kind, err))
	}
	return machine
}

func beginIntakeAttempt(ctx context.Context, tx *sql.Tx, f connectorForm, method string) (intakeAttempt, error) {
	if f.attempt.id != "" {
		if method != f.attempt.method {
			return intakeAttempt{}, herrors.ErrStale
		}
		return f.attempt, nil
	}
	protocol, ok := intakeProtocols[method]
	if !ok {
		return intakeAttempt{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	id := fmt.Sprintf("%s/%d", f.binding.Request, f.revision)
	if err := connectorFormWrite(tx.ExecContext(ctx, `UPDATE connector_intake SET method=?2
		WHERE request=?1 AND method=''`, f.binding.Request, method)); err != nil {
		return intakeAttempt{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO "+protocol.table+"(id,request) VALUES(?1,?2)", id, f.binding.Request); err != nil {
		return intakeAttempt{}, fmt.Errorf("create credential input attempt: %w", err)
	}
	if err := protocol.machine.Create(ctx, tx, clock.System(), fsm.CreateReq{ID: id, Initial: protocol.initial,
		Actor: actorOf(ctx), Deadline: time.Unix(f.expires, 0)}); err != nil {
		return intakeAttempt{}, fmt.Errorf("start credential input attempt: %w", err)
	}
	return intakeAttempt{id: id, method: method}, nil
}

func (a intakeAttempt) transition(ctx context.Context, tx *sql.Tx, req fsm.Request, hook fsm.Hook) error {
	protocol, ok := intakeProtocols[a.method]
	if !ok || a.id == "" {
		return herrors.ErrStale
	}
	req.ID = a.id
	if err := protocol.machine.Transition(ctx, tx, req, hook); err != nil {
		return fmt.Errorf("record %s intake %s: %w", a.method, req.Event, err)
	}
	return nil
}

func intakeRequest(f connectorForm, event, actor string, now time.Time) fsm.Request {
	req := fsm.Request{ID: f.attempt.id, Event: event, Actor: actor, At: now}
	if event != "finish" && event != "cancel" {
		req.DeadlineLimit = time.Unix(f.expires, 0)
	}
	return req
}

func clearProviderAttempt(ctx context.Context, tx *sql.Tx, a intakeAttempt) error {
	switch a.method {
	case "authorization-code":
		return connectorFormWrite(tx.ExecContext(ctx, "UPDATE connector_code_attempts SET login=NULL,state_hash=NULL WHERE id=?1", a.id))
	case "device":
		return connectorFormWrite(tx.ExecContext(ctx, "UPDATE connector_device_attempts SET login=NULL,next_poll=NULL WHERE id=?1", a.id))
	default:
		return herrors.ErrStale
	}
}

func submitPasteAttempt(ctx context.Context, tx *sql.Tx, f connectorForm, now time.Time) error {
	a, err := beginIntakeAttempt(ctx, tx, f, "paste")
	if err != nil {
		return err
	}
	return a.transition(ctx, tx, fsm.Request{Event: "submit", Actor: actorOf(ctx), At: now, DeadlineLimit: time.Unix(f.expires, 0)}, nil)
}

func cancelIntakeAttempt(ctx context.Context, tx *sql.Tx, a intakeAttempt) error {
	if a.id == "" {
		return nil
	}
	protocol, ok := intakeProtocols[a.method]
	if !ok {
		return herrors.ErrStale
	}
	var state string
	if err := tx.QueryRowContext(ctx, "SELECT state FROM fsm_machines WHERE kind=?1 AND id=?2",
		protocol.machine.Kind(), a.id).Scan(&state); err != nil {
		return fmt.Errorf("read current intake attempt: %w", err)
	}
	if protocol.machine.Terminal(state) {
		return nil
	}
	return a.transition(ctx, tx, fsm.Request{Event: "cancel", Actor: actorOf(ctx)}, nil)
}

func replaceIntakeAttempt(ctx context.Context, tx *sql.Tx, f connectorForm) error {
	if err := cancelIntakeAttempt(ctx, tx, f.attempt); err != nil {
		return err
	}
	if f.attempt.id != "" {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+intakeProtocols[f.attempt.method].table+" WHERE id=?1", f.attempt.id); err != nil {
			return fmt.Errorf("erase superseded credential attempt: %w", err)
		}
	}
	return connectorFormWrite(tx.ExecContext(ctx, "UPDATE connector_intake SET method='' WHERE request=?1", f.binding.Request))
}
