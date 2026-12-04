package svc

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

const oauthMachineKind = "connector-oauth"

var oauthMachine = newOAuthMachine()

func newOAuthMachine() *fsm.Machine {
	spec := fsm.Spec{Kind: oauthMachineKind, SQLite: true, Final: []string{"failed"}, LongLived: []string{"complete"},
		Edges: []fsm.Edge{
			{From: "complete", Event: "refresh", To: "refreshing"},
			{From: "refreshing", Event: "refresh-store", To: "complete"},
			{From: "refreshing", Event: "expire", To: "failed"},
			{From: "refreshing", Event: "fail", To: "failed"},
		},
		Deadlines: map[string]fsm.Deadline{"refreshing": {Event: "expire", Actor: "broker", TTL: 20 * time.Second}},
	}
	machine, err := fsm.New(spec)
	if err != nil {
		panic(err)
	}
	return machine
}

func oauthRequest(f connectorForm, event, actor string, now time.Time) fsm.Request {
	return fsm.Request{ID: f.binding.Request, Event: event, Actor: actor, At: now}
}

// The transaction claims the synchronous provider request. A lost response
// cannot dispatch the same code or a second registration.
func claimOAuthEffect(ctx context.Context, tx *sql.Tx, machine *fsm.Machine, r fsm.Request, hook fsm.Hook) error {
	r.Effects = []fsm.Effect{{Topic: r.Event}}
	return machine.Transition(ctx, tx, r, func(ctx context.Context, tx *sql.Tx, change fsm.Change) error { //nolint:wrapcheck // retain stale claim type
		if _, err := tx.ExecContext(ctx, `UPDATE fsm_outbox SET done_at=?1
			WHERE kind=?2 AND machine_id=?3 AND topic=?4 AND done_at IS NULL`, r.At.Unix(), machine.Kind(), r.ID, r.Event); err != nil {
			return fmt.Errorf("record OAuth provider request claim: %w", err)
		}
		if hook != nil {
			return hook(ctx, tx, change)
		}
		return nil
	})
}

func (s connectorOAuthOps) closeOAuthForm(ctx context.Context, tx *sql.Tx, change fsm.Change) error {
	form, err := readConnectorForm(ctx, tx, change.ID)
	if err != nil {
		return err
	}
	if form.state == "ready" && form.version.id != "" {
		if err := holdUncertainConnectorVersion(ctx, tx, form.version, s.deps.Now()); err != nil {
			return err
		}
	}
	return closeConnectorForm(ctx, tx, form, s.deps.Now())
}

func (s connectorOAuthOps) failOAuth(ctx context.Context, f connectorForm) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // retain typed transition failure
		current, err := readConnectorForm(ctx, tx, f.binding.Request)
		if err != nil {
			return err
		}
		if current.revision != f.revision || current.attempt != f.attempt || current.state != f.state {
			return herrors.ErrStale
		}
		if current.state != "ready" {
			return closeConnectorForm(ctx, tx, current, s.deps.Now())
		}
		return oauthMachine.Transition(ctx, tx, oauthRequest(f, "fail", "broker", s.deps.Now()), func(ctx context.Context, tx *sql.Tx, change fsm.Change) error {
			return s.closeOAuthForm(ctx, tx, change)
		})
	})
}

func (s *Server) SweepConnectorIntake(ctx context.Context) {
	go (connectorDeviceOps{connectorOAuthOps{connectorFormOps{s}}}).pollDeviceAuthorizations(ctx)
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := s.deps.Now()
			ops := connectorOAuthOps{connectorFormOps{s}}
			if _, err := oauthMachine.Sweep(ctx, s.db, now, 16, ops.closeOAuthForm); err != nil {
				s.l.Error(ctx, "expire connector OAuth", err)
			}
			if _, err := connectorFormMachine.Sweep(ctx, s.db, now, 16, clearConnectorIntake); err != nil {
				s.l.Error(ctx, "expire connector intake", err)
			}
			expireCredentialCandidates(ctx, s, now)
			if err := s.sweepConnectorOutcomes(ctx); err != nil {
				s.l.Error(ctx, "expire connector outcomes", err)
			}
			if err := sweepKeyringDrafts(ctx, s); err != nil {
				s.l.Error(ctx, "clean discarded keyring drafts", err)
			}
		}
	}
}
