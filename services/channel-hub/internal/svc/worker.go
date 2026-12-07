package svc

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	mv1 "github.com/letya999/h-hub/contracts/model/v1"
	tv1 "github.com/letya999/h-hub/contracts/task/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/log"
)

func (s *Server) Loops(ctx context.Context, l *log.L) {
	if s.deps.TG != nil {
		go s.runTelegram(ctx, l, s.deps.TG)
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	sweep := time.NewTicker(time.Second)
	defer sweep.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			fsm.DispatchOutbox(ctx, s.db, fsm.OutboxPass{Now: s.now, Limit: 32, Retry: time.Second}, s.execEffect, l)
		case <-sweep.C:
			s.sweepPass(ctx, l)
		}
	}
}

func (s *Server) sweepPass(ctx context.Context, l *log.L) {
	for _, m := range []*fsm.Machine{s.intake, s.delivery} {
		if _, err := m.Sweep(ctx, s.db, s.now(), 32, nil); err != nil {
			l.Error(ctx, "channel sweep", err)
		}
	}
	if err := fsm.WriteTick(ctx, s.db, "fsm", s.sub, s.now()); err != nil {
		l.Error(ctx, "watchdog tick", err)
	}
	if err := checkSpawnWatchdog(s, ctx); err != nil {
		l.Error(ctx, "spawn watchdog", err)
	}
}

func (s *Server) execEffect(ctx context.Context, f fsm.OutEffect) (bool, error) {
	switch f.Topic {
	case "dispatch":
		return true, s.dispatch(ctx, f.MachineID)
	case "poll-job":
		return s.pollJob(ctx, f.MachineID)
	case "send":
		return s.send(ctx, f.MachineID)
	case "tg-delete":
		return s.tg.tgDelete(ctx, f.MachineID)
	case "tg-photo":
		return s.tg.tgPhoto(ctx, f.MachineID)
	case "tg-close-request":
		err := s.tg.closeRequestKeyboard(ctx, f.MachineID)
		return err == nil, err
	default:
		return true, fmt.Errorf("unknown channel effect %q", f.Topic)
	}
}

type inputRow struct {
	id, channel, external, chat, topic, kind, payload, body, job, state string
}

func inputOf(ctx context.Context, s *Server, id string) (inputRow, error) {
	var r inputRow
	err := s.db.QueryRowContext(ctx, `SELECT u.id,u.channel,u.external_id,u.chat_id,u.topic,u.kind,
		u.payload,u.body,u.job_id,m.state FROM inbound_updates u
		JOIN fsm.machines m ON m.kind='intake' AND m.id=u.id WHERE u.id=$1`, id).
		Scan(&r.id, &r.channel, &r.external, &r.chat, &r.topic, &r.kind,
			&r.payload, &r.body, &r.job, &r.state)
	if err != nil {
		return r, fmt.Errorf("read intake: %w", err)
	}
	return r, nil
}

func (s *Server) dispatch(ctx context.Context, id string) error {
	r, err := inputOf(ctx, s, id)
	if err != nil {
		return err
	}
	if r.state != "processing" {
		return nil
	}
	if done, err := s.routeKind(ctx, r); done || err != nil {
		return err
	}
	if answered, err := (&requestOps{s}).tryAnswer(ctx, r); answered || err != nil {
		return err
	}
	return s.createIntakeJob(ctx, r, tv1.CreateJobReq{Input: r.body})
}

func (s *Server) createIntakeJob(ctx context.Context, r inputRow, req tv1.CreateJobReq) error {
	client, resolved, err := s.taskClient(ctx, r.channel, r.external)
	if herrors.CodeOf(err) == herrors.CodeNotFound {
		return s.completeText(ctx, r, locale.T(r.telegramLanguage(), "channel.link-required"),
			"channel.phase.refused")
	}
	if err != nil {
		return err
	}
	conv, err := channelConversation(ctx, s.sub, s.deps, conversationAddress(r))
	if err != nil {
		return err
	}
	req.Space, req.Conversation, req.Idem = resolved.Space, conv.Conversation, r.id
	job, err := client.CreateJob(ctx, req)
	if herrors.CodeOf(err) == herrors.CodeNotFound {
		return s.completeText(ctx, r, locale.T(r.telegramLanguage(), "channel.job-space-unavailable"),
			"channel.phase.refused")
	}
	if err != nil {
		return fmt.Errorf("create job: %w", err)
	}
	return s.waitJob(ctx, r, job.ID)
}

// routeKind dispatches the non-job update kinds: intercepted
// secrets, photos and slash commands each have
// their own path; a plain text falls through to the request link
// check and the job flow.
func (s *Server) routeKind(ctx context.Context, r inputRow) (bool, error) {
	switch {
	case r.kind == "secret":
		return true, interceptSecret(ctx, s, r)
	case r.kind == "photo":
		return true, dispatchPhoto(ctx, s, r)
	case strings.HasPrefix(r.body, "/"):
		return true, (&commandOps{s}).command(ctx, r)
	}
	return false, nil
}

// interceptSecret points intercepted chat input to its approved form.
func interceptSecret(ctx context.Context, s *Server, r inputRow) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("secret begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is harmless
	transition := fsm.Request{ID: r.id, Event: "complete", Actor: "channel-hub"}
	if r.channel == "telegram" {
		transition.Effects = []fsm.Effect{{Topic: "tg-delete", Payload: []byte(r.id)}}
	}
	hook := func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
		return enqueueDeliveries(ctx, s, tx, r, []cv1.OutMessage{{
			Kind: "text", Body: locale.T(locale.EN, "channel.secret-hint")}})
	}
	if err := s.intake.Transition(ctx, tx, transition, hook); err != nil {
		return fmt.Errorf("secret intake: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("secret commit: %w", err)
	}
	return nil
}

// dispatchPhoto gates a photo on the caller's active route vision
// flag, then hands the fetch to the tg-photo effect; the refusal is
// localized text, never an opaque error.
func dispatchPhoto(ctx context.Context, s *Server, r inputRow) error {
	mc, err := (&commandOps{s}).modelClient(ctx, r.channel, r.external)
	if herrors.CodeOf(err) == herrors.CodeNotFound {
		return s.completeText(ctx, r, locale.T(locale.EN, "channel.link-required"),
			"channel.phase.refused")
	}
	if err != nil {
		return err
	}
	rt, err := mc.Routes(ctx, mv1.RoutesReq{})
	if err != nil {
		return fmt.Errorf("routes: %w", err)
	}
	vision := false
	for _, x := range rt.Routes {
		if x.Name == rt.Default {
			vision = x.Vision
		}
	}
	if !vision {
		return s.completeText(ctx, r, locale.T(locale.EN, "channel.photo-no-vision"),
			"channel.phase.refused")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("photo begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is harmless
	if err := s.intake.Transition(ctx, tx, fsm.Request{ID: r.id, Event: "photo-fetch",
		Actor: "channel-hub", Effects: []fsm.Effect{{Topic: "tg-photo", Payload: []byte(r.id)}}}, nil); err != nil {
		return fmt.Errorf("photo intake: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("photo commit: %w", err)
	}
	return nil
}

func (s *Server) waitJob(ctx context.Context, r inputRow, job string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("wait begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is harmless
	hook := func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
		if _, err := tx.ExecContext(ctx, `UPDATE inbound_updates SET job_id=$1 WHERE id=$2`, job, r.id); err != nil {
			return fmt.Errorf("record job: %w", err)
		}
		if r.channel == "telegram" {
			return enqueueDelivery(ctx, s, tx, r, cv1.OutMessage{
				Kind: "status", Body: locale.T(r.telegramLanguage(), phaseKey("running"))})
		}
		return nil
	}
	if err := s.intake.Transition(ctx, tx, fsm.Request{ID: r.id, Event: "wait", Actor: "channel-hub",
		Effects: []fsm.Effect{{Topic: "poll-job", Payload: []byte(job)}}}, hook); err != nil {
		return fmt.Errorf("wait intake: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("wait commit: %w", err)
	}
	return nil
}

func (s *Server) pollJob(ctx context.Context, id string) (bool, error) {
	r, err := inputOf(ctx, s, id)
	if err != nil {
		return false, err
	}
	if r.state == "completed" || r.state == "failed" {
		return true, nil
	}
	if r.state != "waiting" {
		return false, fmt.Errorf("poll intake state %q", r.state)
	}
	client, _, err := s.taskClient(ctx, r.channel, r.external)
	if err != nil {
		return false, err
	}
	job, err := client.GetJob(ctx, tv1.GetJobReq{ID: r.job})
	if err != nil {
		return false, fmt.Errorf("get job: %w", err)
	}
	if !job.Job.Done {
		if r.channel == "telegram" {
			return false, s.tg.tgStatusPass(ctx, r, phaseKey(job.Job.State))
		}
		return false, nil
	}
	return true, completeJob(ctx, s, r, job.Job)
}

func completeJob(ctx context.Context, s *Server, r inputRow, job tv1.JobInfo) error {
	answer := job.Result
	if job.State == "failed" && answer == tv1.OwnerRequestExpired {
		return s.completeText(ctx, r, locale.T(r.telegramLanguage(), "channel.approval-expired"))
	}
	if job.State != "succeeded" || answer == "" {
		answer = locale.T(r.telegramLanguage(), "channel.job-failed", "state", job.State)
	}
	return s.completeText(ctx, r, answer, phaseKey(job.State))
}

// phaseKey maps a job state onto the status-message vocabulary; the
// status text carries a phase word only, never content.
func phaseKey(state string) string {
	switch state {
	case "succeeded":
		return "channel.phase.done"
	case "failed", "cancelled", "quarantined":
		return "channel.phase.failed"
	case "uncertain":
		return "channel.phase.uncertain"
	default:
		return "channel.phase.working"
	}
}

func (s *Server) completeText(ctx context.Context, r inputRow, answer string, phase ...string) error {
	final := "channel.phase.done"
	if len(phase) > 0 {
		final = phase[0]
	}
	parts := renderAnswer(r.channel, answer)
	if r.channel == "telegram" {
		switch {
		case final != "channel.phase.done":
			parts = append(parts, cv1.OutMessage{Kind: "status", Body: locale.T(r.telegramLanguage(), final)})
		case r.job != "":
			parts[0].Kind = "answer"
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("complete begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is harmless
	hook := func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
		return enqueueDeliveries(ctx, s, tx, r, parts)
	}
	if err := s.intake.Transition(ctx, tx, fsm.Request{ID: r.id, Event: "complete", Actor: "channel-hub"}, hook); err != nil {
		return fmt.Errorf("complete intake: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("complete commit: %w", err)
	}
	return nil
}

func enqueueDeliveries(ctx context.Context, s *Server, tx *sql.Tx, r inputRow, parts []cv1.OutMessage) error {
	for _, p := range parts {
		if err := enqueueDelivery(ctx, s, tx, r, p); err != nil {
			return err
		}
	}
	return nil
}

func enqueueDelivery(ctx context.Context, s *Server, tx *sql.Tx, r inputRow, p cv1.OutMessage) error {
	deliveryID, err := randomID("d-")
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO deliveries(id,external_id,kind,body,channel,chat_id,topic,intake_id,progress)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$3='status' AND $5='telegram' AND EXISTS(
			SELECT 1 FROM fsm.machines WHERE kind='intake' AND id=$8 AND state='waiting'))`, deliveryID, r.external, p.Kind, p.Body,
		r.channel, r.chat, r.topic, r.id); err != nil {
		return fmt.Errorf("delivery insert: %w", err)
	}
	if err := s.delivery.Create(ctx, tx, clock{s.deps.Now}, fsm.CreateReq{ID: deliveryID, Initial: "queued", Actor: "channel-hub"}); err != nil {
		return fmt.Errorf("delivery create: %w", err)
	}
	if err := s.delivery.Transition(ctx, tx, fsm.Request{ID: deliveryID, Event: "send", Actor: "channel-hub",
		Effects: []fsm.Effect{{Topic: "send", Payload: []byte(deliveryID)}}}, nil); err != nil {
		return fmt.Errorf("delivery send: %w", err)
	}
	return nil
}

// send routes the "send" effect to the channel's sender. The mock
// sender appends to mock_outbox; telegram performs a Bot API call.
func (s *Server) send(ctx context.Context, id string) (bool, error) {
	var channel string
	err := s.db.QueryRowContext(ctx,
		`SELECT channel FROM deliveries WHERE id=$1`, id).Scan(&channel)
	if err != nil {
		return false, fmt.Errorf("send channel: %w", err)
	}
	if channel == "telegram" {
		return s.tg.sendTelegram(ctx, id)
	}
	return true, sendMockDelivery(ctx, s, id)
}

func sendMockDelivery(ctx context.Context, s *Server, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("send begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is harmless
	var state string
	if err := tx.QueryRowContext(ctx, `SELECT state FROM fsm.machines WHERE kind='delivery' AND id=$1`, id).Scan(&state); err != nil {
		return fmt.Errorf("delivery state: %w", err)
	}
	if state == "sent" {
		return nil
	}
	if state != "sending" {
		return herrors.New(herrors.CodeConflict, "err.machine-state")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO mock_outbox(delivery_id,external_id,kind,body)
		SELECT id,external_id,kind,body FROM deliveries WHERE id=$1 ON CONFLICT(delivery_id) DO NOTHING`, id); err != nil {
		return fmt.Errorf("mock send: %w", err)
	}
	if err := s.delivery.Transition(ctx, tx, fsm.Request{ID: id, Event: "ack", Actor: "mock"}, nil); err != nil {
		return fmt.Errorf("delivery ack: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("send commit: %w", err)
	}
	return nil
}
