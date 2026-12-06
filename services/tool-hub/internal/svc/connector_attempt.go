package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

const attemptKind = "connector-attempt"

var attemptStages = map[string]fsm.Deadline{
	"approved":        {Event: "expire", Actor: "tool-hub", TTL: 2 * time.Minute},
	"slot-reserved":   {Event: "expire", Actor: "tool-hub", TTL: 2 * time.Minute},
	"building":        {Event: "expire", Actor: "tool-hub", TTL: 6 * time.Minute},
	"built":           {Event: "expire", Actor: "tool-hub", TTL: 2 * time.Minute},
	"form-open":       {Event: "expire", Actor: "owner", TTL: 4 * time.Minute},
	"verifying":       {Event: "expire", Actor: "tool-hub", TTL: 2 * time.Minute},
	"awaiting-review": {Event: "expire", Actor: "owner", TTL: 3 * time.Minute},
}

var attemptMachine = newAttemptMachine()

func newAttemptMachine() *fsm.Machine {
	spec := fsm.Spec{Kind: attemptKind, Final: []string{"ready", "failed", "expired", "cancelled"},
		Deadlines: attemptStages, Edges: []fsm.Edge{
			{From: "approved", Event: "reserve", To: "slot-reserved"},
			{From: "slot-reserved", Event: "build", To: "building"},
			{From: "building", Event: "built", To: "built"},
			{From: "built", Event: "open-form", To: "form-open"},
			{From: "built", Event: "verify", To: "verifying"},
			{From: "form-open", Event: "verify", To: "verifying"},
			{From: "verifying", Event: "open-form", To: "form-open"},
			{From: "verifying", Event: "ready", To: "ready"},
			{From: "verifying", Event: "review", To: "awaiting-review"},
		}}
	for stage := range attemptStages {
		spec.Edges = append(spec.Edges, fsm.Edge{From: stage, Event: "expire", To: "expired"},
			fsm.Edge{From: stage, Event: "fail", To: "failed"}, fsm.Edge{From: stage, Event: "cancel", To: "cancelled"})
	}
	m, err := fsm.New(spec)
	if err != nil {
		panic(err)
	}
	return m
}

type connectorAttempt struct {
	id, revision           int64
	approval, digest, slot string
	stage                  string
	expires, deadline      time.Time
}

func (a connectorAttempt) key() string { return strconv.FormatInt(a.id, 10) }

const attemptSelect = `SELECT a.id,a.approval,a.digest,COALESCE(a.connector,''),m.state,a.expires_at,COALESCE(m.deadline_at,a.expires_at),m.version
	FROM connector_attempts a JOIN fsm.machines m ON m.kind='connector-attempt' AND m.id=a.id::text `

func scanAttempt(row store.RowScanner) (connectorAttempt, error) {
	var a connectorAttempt
	err := row.Scan(&a.id, &a.approval, &a.digest, &a.slot, &a.stage, &a.expires, &a.deadline, &a.revision)
	if errors.Is(err, sql.ErrNoRows) {
		return a, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if err != nil {
		return a, fmt.Errorf("read connector attempt: %w", err)
	}
	return a, nil
}

func startConnectorAttempt(ctx context.Context, s *Server, approved ownerreq.ApprovedAction, digest string) (connectorAttempt, error) {
	now := s.deps.Now()
	deadline := approved.AcceptedAt.Add(20 * time.Minute)
	if !approved.Deadline.IsZero() && approved.Deadline.Before(deadline) {
		deadline = approved.Deadline
	}
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) (connectorAttempt, error) { //nolint:wrapcheck // preserve attempt refusal
		if err := lockAttemptApproval(ctx, tx, approved.Request); err != nil {
			return connectorAttempt{}, err
		}
		a, err := scanAttempt(tx.QueryRowContext(ctx, attemptSelect+" WHERE a.approval=$1 ORDER BY a.id DESC LIMIT 1", approved.Request))
		if herrors.CodeOf(err) != herrors.CodeNotFound {
			if err == nil && a.digest != digest {
				err = herrors.ErrStale
			}
			return a, err
		}
		if digest == "" || !deadline.After(now) {
			return connectorAttempt{}, herrors.ErrStale
		}
		return insertConnectorAttempt(ctx, tx, connectorAttempt{approval: approved.Request, digest: digest, stage: "approved", expires: deadline}, now)
	})
}

func lockAttemptApproval(ctx context.Context, tx *sql.Tx, approval string) error {
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,1))", approval); err != nil {
		return fmt.Errorf("serialize connector approval attempts: %w", err)
	}
	return nil
}

func insertConnectorAttempt(ctx context.Context, tx *sql.Tx, a connectorAttempt, now time.Time) (connectorAttempt, error) {
	err := tx.QueryRowContext(ctx, `INSERT INTO connector_attempts(approval,digest,connector,expires_at)
		VALUES ($1,$2,NULLIF($3,''),$4) RETURNING id`, a.approval, a.digest, a.slot, a.expires).Scan(&a.id)
	if err != nil {
		return a, fmt.Errorf("store connector attempt revision: %w", err)
	}
	a.deadline = stageDeadline(a.stage, now, a.expires)
	err = attemptMachine.Create(ctx, tx, hubClock{func() time.Time { return now }},
		fsm.CreateReq{ID: a.key(), Initial: a.stage, Actor: "tool-hub", Deadline: a.deadline})
	if err != nil {
		return a, fmt.Errorf("open connector attempt: %w", err)
	}
	return a, queueAttemptStatusTx(ctx, tx, a.id)
}

func stageDeadline(stage string, now, cap time.Time) time.Time {
	deadline := now.Add(attemptStages[stage].TTL)
	if cap.Before(deadline) {
		return cap
	}
	return deadline
}

type attemptStep struct {
	event, next string
	save        fsm.Hook
}

func stepConnectorAttempt(ctx context.Context, s *Server, a *connectorAttempt, step attemptStep) error {
	now := s.deps.Now()
	req := fsm.Request{ID: a.key(), Event: step.event, Actor: "tool-hub", At: now}
	if !a.deadline.After(now) {
		return herrors.ErrStale
	}
	if !attemptMachine.Terminal(step.next) {
		req.Deadline = stageDeadline(step.next, now, a.expires)
	}
	err := store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error {
		return attemptMachine.Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, ch fsm.Change) error {
			if step.save != nil {
				if err := step.save(ctx, tx, ch); err != nil {
					return err
				}
			}
			return queueAttemptStatusTx(ctx, tx, a.id)
		})
	})
	if err != nil {
		return fmt.Errorf("move connector attempt to %s: %w", step.next, err)
	}
	a.stage, a.deadline = step.next, req.Deadline
	return nil
}

func reserveAttemptSlot(ctx context.Context, s *Server, a *connectorAttempt, conn string) error { //nolint:gocognit // one durable state-machine mapping; splitting would obscure the stage order
	if a.slot == conn {
		return nil
	}
	if a.stage != "approved" {
		return herrors.ErrStale
	}
	return stepConnectorAttempt(ctx, s, a, attemptStep{event: "reserve", next: "slot-reserved",
		save: func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
			if err := lockAttemptApproval(ctx, tx, conn); err != nil {
				return err
			}
			previous, err := latestConnectorAttempt(ctx, tx, conn)
			if err != nil && herrors.CodeOf(err) != herrors.CodeNotFound {
				return err
			}
			if err == nil && !attemptMachine.Terminal(previous.stage) {
				if err := attemptMachine.Transition(ctx, tx, fsm.Request{ID: previous.key(), Event: "cancel", Actor: "tool-hub"}, nil); err != nil {
					return fmt.Errorf("supersede connector attempt: %w", err)
				}
				if err := queueAttemptStatusTx(ctx, tx, previous.id); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE connector_attempts SET connector=$2 WHERE id=$1", a.id, conn); err != nil {
				return fmt.Errorf("link the reserved connector slot: %w", err)
			}
			a.slot = conn
			return nil
		}})
}

func checkpointCredentialAttempt(ctx context.Context, s *Server, a *connectorAttempt, state string) error {
	switch {
	case a.id == 0:
		return nil
	case (state == "pending" || state == "ready") && (a.stage == "built" || a.stage == "form-open"):
		return stepConnectorAttempt(ctx, s, a, attemptStep{event: "verify", next: "verifying"})
	case (state == "open" || state == "unpaired" || state == "pairing") && (a.stage == "built" || a.stage == "verifying"):
		return stepConnectorAttempt(ctx, s, a, attemptStep{event: "open-form", next: "form-open"})
	}
	return nil
}

func pauseFailedAttempt(ctx context.Context, s *Server, a *connectorAttempt) error {
	if err := stepConnectorAttempt(ctx, s, a, attemptStep{event: "fail", next: "failed"}); err != nil {
		return err
	}
	return ownerreq.ErrAwaitingExternalInput
}

func awaitAttemptReview(ctx context.Context, s *Server, a *connectorAttempt, outcome string, err error) (string, error) {
	if err == nil && a.stage != "awaiting-review" {
		err = stepConnectorAttempt(ctx, s, a, attemptStep{event: "review", next: "awaiting-review"})
	}
	return outcome, err
}

func finishConnectorAttempt(ctx context.Context, s *Server, conn connectorRow, outcome string) (string, error) {
	if err := awaitConnectorCatalog(ctx, s.db, conn.id); err != nil {
		if herrors.CodeOf(err) == herrors.CodeUncertain && conn.attempt.stage == "verifying" {
			return "", pauseFailedAttempt(ctx, s, &conn.attempt)
		}
		return "", fmt.Errorf("%w: wait for catalog projection: %w", ownerreq.ErrAwaitingExternalInput, err)
	}
	if conn.attempt.stage == "verifying" {
		return outcome, stepConnectorAttempt(ctx, s, &conn.attempt, attemptStep{event: "ready", next: "ready"})
	}
	return outcome, nil
}

func latestConnectorAttempt(ctx context.Context, db recipeWriter, conn string) (connectorAttempt, error) {
	return scanAttempt(db.QueryRowContext(ctx, attemptSelect+" WHERE a.connector=$1 ORDER BY a.id DESC LIMIT 1", conn))
}

func retryConnectorAttempt(ctx context.Context, s *Server, conn string, revision int64) (connectorAttempt, error) {
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) (connectorAttempt, error) { //nolint:wrapcheck // preserve stale attempt refusal
		if err := lockAttemptApproval(ctx, tx, conn); err != nil {
			return connectorAttempt{}, err
		}
		a, err := latestConnectorAttempt(ctx, tx, conn)
		if err != nil {
			return a, err
		}
		now := s.deps.Now()
		if a.id != revision || a.stage != "failed" || !a.expires.After(now) {
			return a, herrors.ErrStale
		}
		err = tx.QueryRowContext(ctx, `SELECT h.from_state FROM fsm.history h JOIN fsm.machines approval
			ON approval.kind='owner_request' AND approval.id=$2 AND approval.state='applying'
			WHERE h.kind='connector-attempt' AND h.id=$1 AND h.event='fail' ORDER BY h.seq DESC LIMIT 1`,
			a.key(), a.approval).Scan(&a.stage)
		if errors.Is(err, sql.ErrNoRows) {
			return a, herrors.ErrStale
		}
		if err != nil {
			return a, fmt.Errorf("read resumable connector step: %w", err)
		}
		a, err = insertConnectorAttempt(ctx, tx, a, now)
		if err == nil && a.stage == "verifying" {
			err = retryConnectorCatalog(ctx, tx, conn, a.key(), now)
		}
		return a, err
	})
}

func expireConnectorAttempt(ctx context.Context, tx *sql.Tx, ch fsm.Change) error {
	if seq, parseErr := strconv.ParseInt(ch.ID, 10, 64); parseErr == nil {
		if err := queueAttemptStatusTx(ctx, tx, seq); err != nil {
			return err
		}
	}
	var id string
	err := tx.QueryRowContext(ctx, `SELECT a.connector FROM connector_attempts a JOIN fsm.machines m
		ON m.kind='connector' AND m.id=a.connector AND m.state='pending'
		WHERE a.id=$1::bigint AND NOT EXISTS (SELECT 1 FROM connector_attempts newer WHERE newer.connector=a.connector AND newer.id>a.id)`,
		ch.ID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read expired attempt slot: %w", err)
	}
	return connectorMachine().Transition(ctx, tx, fsm.Request{ID: id, Event: "expire", Actor: "tool-hub"}, connectorDeadlineHook) //nolint:wrapcheck // preserve the FSM refusal
}
