package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	chv1 "github.com/letya999/h-hub/contracts/channel/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
)

// The connector-install operation projects the attempt machine into
// user-visible steps. Each step owns a set of machine stages; the current
// step is the one containing the machine's stage. A waiting-user step names
// what the user must do instead of estimating a duration.
var attemptStepStages = []struct {
	id, label string
	stages    []string
}{
	{id: "prepare", label: "Prepare", stages: []string{"approved", "slot-reserved", "building", "built"}},
	{id: "credential", label: "Credential", stages: []string{"form-open"}},
	{id: "verify", label: "Verify", stages: []string{"verifying", "awaiting-review"}},
}

type attemptTransition struct {
	toState, event string
	at             time.Time
}

type attemptOperationView struct {
	id           string
	target       string
	owner        string
	conversation string
	stage        string
	expires      time.Time
	history      []attemptTransition
	revision     int64
}

func attemptStepIndex(stage string) int {
	for i, step := range attemptStepStages {
		if slices.Contains(step.stages, stage) {
			return i
		}
	}
	return -1
}

func terminalOutcome(stage string) string {
	switch stage {
	case "ready":
		return "done"
	case "failed":
		return "failed"
	case "expired":
		return "expired"
	case "cancelled":
		return "cancelled"
	}
	return ""
}

// failureStepIndex locates the step the machine occupied before its terminal
// transition; a machine that never entered any step fails in prepare.
func failureStepIndex(history []attemptTransition) int {
	for i := len(history) - 1; i >= 0; i-- {
		if idx := attemptStepIndex(history[i].toState); idx >= 0 {
			return idx
		}
	}
	return 0
}

func firstEntry(history []attemptTransition, stages []string) time.Time {
	for _, row := range history {
		if slices.Contains(stages, row.toState) {
			return row.at
		}
	}
	return time.Time{}
}

// stepExit is the first transition landing outside the step's stages after
// the step was entered. Forward progress and the form/verify correction
// loop both exit through it honestly.
func stepExit(history []attemptTransition, stages []string, entered time.Time) time.Time {
	if entered.IsZero() {
		return time.Time{}
	}
	for _, row := range history {
		if row.at.Before(entered) {
			continue
		}
		if !slices.Contains(stages, row.toState) {
			return row.at
		}
	}
	return time.Time{}
}

func unixOrZero(at time.Time) int64 {
	if at.IsZero() {
		return 0
	}
	return at.Unix()
}

// projectAttemptOperation renders one full snapshot at the machine's
// current revision. Step times come from transition history only; a step
// that never started carries no fabricated timestamps.
func projectAttemptOperation(v attemptOperationView, created time.Time) chv1.OperationStatus { //nolint:gocognit,cyclop // one durable state-machine mapping; splitting would obscure the stage order
	current := attemptStepIndex(v.stage)
	outcome := terminalOutcome(v.stage)
	terminal := outcome != ""
	waiting := attemptStages[v.stage].Actor == "owner"
	if terminal {
		current = failureStepIndex(v.history)
		if outcome == "done" {
			current = len(attemptStepStages)
		}
	}
	steps := make([]chv1.OperationStep, 0, len(attemptStepStages))
	for i, def := range attemptStepStages {
		step := chv1.OperationStep{ID: def.id, Label: def.label, State: chv1.StepPending}
		entered := firstEntry(v.history, def.stages)
		switch {
		case terminal && i < current:
			step.State = chv1.StepDone
		case terminal && i == current:
			step.State = chv1.StepFailed
		case terminal:
			step.State = chv1.StepSkipped
		case i < current:
			step.State = chv1.StepDone
		case i == current && waiting:
			step.State = chv1.StepWaitingUser
		case i == current:
			step.State = chv1.StepRunning
		}
		if step.State != chv1.StepSkipped && step.State != chv1.StepPending {
			step.Started = unixOrZero(entered)
		}
		if step.State == chv1.StepDone {
			step.Finished = unixOrZero(stepExit(v.history, def.stages, entered))
		}
		if step.State == chv1.StepRunning || step.State == chv1.StepWaitingUser {
			step.Bound = v.expires.Unix()
		}
		steps = append(steps, step)
	}
	status := chv1.OperationStatus{
		Operation: "connector-attempt-" + v.id, Owner: v.owner, Conversation: v.conversation,
		Kind: "connector-install", Title: v.target, Steps: steps,
		StartedAt: created.Unix(), Revision: v.revision, Notify: terminal || waiting,
	}
	if terminal {
		status.Outcome = &chv1.OperationResult{State: outcome}
	}
	return status
}

const attemptStatusTopic = "operation-status"

// queueAttemptStatusTx records the publication intent in the transition's
// own transaction, so a snapshot can neither be lost nor published for a
// state that never committed.
func queueAttemptStatusTx(ctx context.Context, tx *sql.Tx, id int64) error {
	key := strconv.FormatInt(id, 10)
	_, err := tx.ExecContext(ctx, `INSERT INTO fsm.outbox(kind,machine_id,topic,payload)
		VALUES($1,$2,$3,convert_to($4,'UTF8'))`, attemptKind, key, attemptStatusTopic, key)
	if err != nil {
		return fmt.Errorf("queue operation status: %w", err)
	}
	return nil
}

func loadAttemptHistory(ctx context.Context, db *sql.DB, key string) ([]attemptTransition, time.Time, error) {
	rows, err := db.QueryContext(ctx, `SELECT to_state,event,at FROM fsm.history
		WHERE kind=$1 AND id=$2 ORDER BY seq`, attemptKind, key)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("read attempt history: %w", err)
	}
	defer rows.Close() //nolint:errcheck // best-effort close before returning scan state
	var history []attemptTransition
	var created time.Time
	for rows.Next() {
		var row attemptTransition
		if err := rows.Scan(&row.toState, &row.event, &row.at); err != nil {
			return nil, time.Time{}, fmt.Errorf("scan attempt history: %w", err)
		}
		if row.event == "create" {
			created = row.at
		}
		history = append(history, row)
	}
	if err := rows.Err(); err != nil {
		return nil, time.Time{}, fmt.Errorf("iterate attempt history: %w", err)
	}
	return history, created, nil
}

func loadAttemptOperationView(ctx context.Context, db *sql.DB, key string) (attemptOperationView, time.Time, error) {
	var view attemptOperationView
	a, err := scanAttempt(db.QueryRowContext(ctx, attemptSelect+" WHERE a.id=$1::bigint", key))
	if errors.Is(err, sql.ErrNoRows) || herrors.CodeOf(err) == herrors.CodeNotFound {
		return view, time.Time{}, nil
	}
	if err != nil {
		return view, time.Time{}, err
	}
	var owner, conv, action, target string
	err = db.QueryRowContext(ctx, `SELECT q.owner,q.conversation,q.action_key,COALESCE(c.target,'')
		FROM owner_requests q LEFT JOIN connectors c ON c.owner=q.owner AND c.space=q.space
		AND c.id=COALESCE(NULLIF($2,''),CASE WHEN starts_with(q.action_key,$3) THEN split_part(q.action_key,'/',3) END) WHERE q.id=$1`,
		a.approval, a.slot, "durable/"+connectorEditAction).Scan(&owner, &conv, &action, &target)
	if err != nil {
		return view, time.Time{}, fmt.Errorf("read attempt approval: %w", err)
	}
	action, _ = ownerreq.DurableActionKey(action)
	if raw, ok := strings.CutPrefix(action, externalApproval); ok {
		if review, decErr := thv1.DecodeConnectorReview(raw); decErr == nil && review.Target != "" {
			target = review.Target
		}
	}
	history, created, err := loadAttemptHistory(ctx, db, key)
	if err != nil {
		return view, time.Time{}, err
	}
	view = attemptOperationView{id: key, target: target, owner: owner, conversation: conv,
		stage: a.stage, expires: a.deadline, history: history, revision: a.revision}
	return view, created, nil
}

// publishAttemptOperation projects the current machine state and delivers it
// to the channel. Intermediate revisions may be coalesced away because the
// highest revision always wins at the renderer.
func publishAttemptOperation(ctx context.Context, s *Server, effect fsm.OutEffect) error {
	view, created, err := loadAttemptOperationView(ctx, s.db, effect.MachineID)
	if err != nil {
		return err
	}
	if view.id == "" {
		return nil
	}
	status := projectAttemptOperation(view, created)
	if !status.Valid() {
		return fmt.Errorf("attempt %s projected an invalid status", effect.MachineID)
	}
	client, err := requestChannel(s, ctx)
	if err != nil {
		return err
	}
	_, err = client.PublishStatus(ctx, chv1.PublishStatusReq{Status: status})
	switch herrors.CodeOf(err) {
	case herrors.CodeInvalid, herrors.CodeNotFound, herrors.CodeForbidden:
		s.l.Error(ctx, "operation status refused", err)
		return nil
	}
	if err != nil {
		return fmt.Errorf("publish operation status: %w", err)
	}
	return nil
}
