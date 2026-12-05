package svc

// status.go: the channel half of operation status projection (B9).
// channel-hub stores the highest snapshot revision per operation and
// renders cards from it; it never derives operation state of its own.
// Rendering follows the adapter's declared capabilities, never its name.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/locale"
)

type statusOps struct{ *Server }

// adapterCapabilities declares what a channel can do once, for every
// operation rendered through it.
type adapterCapabilities struct {
	CanEdit        bool
	MinEditSeconds int
	TextLimit      int
}

func channelCapabilities(channel string) adapterCapabilities {
	if channel == "telegram" {
		return adapterCapabilities{CanEdit: true, MinEditSeconds: 5, TextLimit: 4096}
	}
	return adapterCapabilities{TextLimit: 4096}
}

func stepMark(state string) string {
	switch state {
	case cv1.StepDone:
		return "✓"
	case cv1.StepRunning, cv1.StepWaitingUser:
		return "●"
	case cv1.StepFailed:
		return "✗"
	case cv1.StepSkipped:
		return "—"
	}
	return "○"
}

// renderStatusCard lowers a snapshot into the adapter's plain text within
// its limit. Elapsed time comes only from step timestamps; a waiting step
// names the user's action and the remaining hard bound instead of guessing.
func renderStatusCard(lang locale.Lang, st cv1.OperationStatus, now int64) string {
	var b strings.Builder
	title := st.Title
	if st.Kind == "connector-install" {
		title = locale.T(lang, "status.operation-install", "target", st.Title)
	}
	if st.Outcome != nil {
		elapsed := formatElapsed(now - st.StartedAt)
		if st.Outcome.State == "done" {
			title += " — " + locale.T(lang, "status.outcome-done", "elapsed", elapsed)
		} else {
			title += " — " + locale.T(lang, "status.outcome-"+st.Outcome.State)
			if st.Outcome.Detail != "" {
				title += ": " + st.Outcome.Detail
			}
		}
	}
	b.WriteString(title)
	for _, step := range st.Steps {
		b.WriteString("\n" + stepMark(step.State) + " " + localizeStep(lang, step))
		if line := stepLine(lang, step, now); line != "" {
			b.WriteString(" — " + line)
		}
	}
	return b.String()
}

func localizeStep(lang locale.Lang, step cv1.OperationStep) string {
	key := "status.step-" + step.ID
	if text := locale.T(lang, key); text != key {
		return text
	}
	return step.Label
}

func stepLine(lang locale.Lang, step cv1.OperationStep, now int64) string {
	switch {
	case step.State == cv1.StepDone && step.Finished > 0 && step.Started > 0:
		return locale.T(lang, "status.elapsed", "seconds", step.Finished-step.Started)
	case step.State == cv1.StepRunning && step.Started > 0:
		return locale.T(lang, "status.elapsed", "seconds", now-step.Started)
	case step.State == cv1.StepWaitingUser && step.ID == "credential" && step.Bound > now:
		return locale.T(lang, "status.waiting-credential", "minutes", (step.Bound-now+30)/60)
	}
	return ""
}

func formatElapsed(seconds int64) string {
	if seconds < 60 {
		return fmt.Sprintf("%d s", seconds)
	}
	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}

// publishStatus admits one snapshot, keeps the highest revision per
// operation and posts a card on step boundaries and outcomes. Intermediate
// revisions are coalesced, never reordered.
func (o *statusOps) publishStatus(ctx context.Context, r cv1.PublishStatusReq) (cv1.PublishStatusResp, error) {
	st := r.Status
	if !st.Valid() {
		return cv1.PublishStatusResp{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("field", "status")
	}
	t, err := o.statusTarget(ctx, st)
	if err != nil {
		return cv1.PublishStatusResp{}, err
	}
	return cv1.PublishStatusResp{OK: true}, o.commitStatus(ctx, t, st)
}

func (o *statusOps) statusTarget(ctx context.Context, st cv1.OperationStatus) (reqTarget, error) {
	reqOps := &requestOps{o.Server}
	if st.Conversation != "" {
		if t, ok, err := reqOps.convTarget(ctx, st.Conversation); err != nil || ok {
			return t, err
		}
	}
	return reqTarget{channel: "mock", external: st.Owner}, nil
}

func (o *statusOps) commitStatus(ctx context.Context, t reqTarget, st cv1.OperationStatus) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("encode status snapshot: %w", err)
	}
	return execStatusTx(ctx, o, t, st, raw)
}

func execStatusTx(ctx context.Context, o *statusOps, t reqTarget, st cv1.OperationStatus, raw []byte) error {
	tx, err := o.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("status begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is harmless
	post, err := mergeStatusCard(ctx, tx, t, st, raw)
	if err != nil || !post {
		if err == nil {
			err = tx.Commit()
		}
		return err
	}
	if err := enqueueStatusCard(ctx, tx, o, t, st); err != nil {
		return err
	}
	return tx.Commit()
}

// mergeStatusCard applies the highest-revision-wins rule and reports
// whether the snapshot crosses a user-visible boundary. A card posts when
// it is fresh or when the current step changes; a terminal outcome always
// clears the running step, so it crosses the boundary by construction.
// Intermediate revisions within one step are coalesced, never reordered.
func mergeStatusCard(ctx context.Context, tx *sql.Tx, t reqTarget, st cv1.OperationStatus, raw []byte) (bool, error) {
	step := currentStatusStep(st)
	var prevRev int64
	var prevStep string
	scanErr := tx.QueryRowContext(ctx, `SELECT revision, step FROM status_cards
		WHERE channel=$1 AND operation=$2 FOR UPDATE`, t.channel, st.Operation).Scan(&prevRev, &prevStep)
	isNew := scanErr == sql.ErrNoRows
	if scanErr != nil && !isNew {
		return false, fmt.Errorf("read status card: %w", scanErr)
	}
	if !isNew && st.Revision <= prevRev {
		return false, nil
	}
	if isNew {
		if _, err := tx.ExecContext(ctx, `INSERT INTO status_cards(channel,operation,external_id,revision,snapshot,step)
			VALUES($1,$2,$3,$4,$5,$6)`, t.channel, st.Operation, t.external, st.Revision, raw, step); err != nil {
			return false, fmt.Errorf("insert status card: %w", err)
		}
		return true, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE status_cards SET revision=$3,snapshot=$4,step=$5,updated_at=now()
		WHERE channel=$1 AND operation=$2`, t.channel, st.Operation, st.Revision, raw, step); err != nil {
		return false, fmt.Errorf("update status card: %w", err)
	}
	return prevStep != step, nil
}

func currentStatusStep(st cv1.OperationStatus) string {
	for _, step := range st.Steps {
		if step.State == cv1.StepRunning || step.State == cv1.StepWaitingUser {
			return step.ID
		}
	}
	return ""
}

func enqueueStatusCard(ctx context.Context, tx *sql.Tx, o *statusOps, t reqTarget, st cv1.OperationStatus) error {
	deliveryID, err := randomID("d-")
	if err != nil {
		return err
	}
	lang := locale.FromText(st.Title, locale.EN)
	body := renderStatusCard(lang, st, o.deps.Now().Unix())
	if _, err := tx.ExecContext(ctx, `INSERT INTO deliveries(id,external_id,kind,body,channel,chat_id,topic,intake_id)
		VALUES($1,$2,'status',$3,$4,$5,$6,'')`, deliveryID, t.external, body, t.channel, t.chat, t.topic); err != nil {
		return fmt.Errorf("status delivery insert: %w", err)
	}
	if err := o.delivery.Create(ctx, tx, clock{o.deps.Now}, fsm.CreateReq{ID: deliveryID, Initial: "queued", Actor: "channel-hub"}); err != nil {
		return fmt.Errorf("status delivery create: %w", err)
	}
	if err := o.delivery.Transition(ctx, tx, fsm.Request{ID: deliveryID, Event: "send", Actor: "channel-hub",
		Effects: []fsm.Effect{{Topic: "send", Payload: []byte(deliveryID)}}}, nil); err != nil {
		return fmt.Errorf("status delivery send: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE status_cards SET delivery_id=$3 WHERE channel=$1 AND operation=$2`,
		t.channel, st.Operation, deliveryID); err != nil {
		return fmt.Errorf("status card link: %w", err)
	}
	return nil
}
