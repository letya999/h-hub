package ownerreq

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	orv1 "github.com/letya999/h-hub/contracts/ownerreq/v1"
	tv1 "github.com/letya999/h-hub/contracts/task/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/store"
)

func (s *Server) Handlers() orv1.Handlers {
	return orv1.Handlers{CreateRequest: s.createRequest,
		AnswerRequest: s.answerRequest, GetRequest: s.getRequest,
		BindRequest: s.bindRequest}
}

type caller struct {
	run     bool
	claims  idv1.RunClaims
	action  string
	human   bool
	group   string
	durable bool
}

func errRequestNotFound() error {
	return herrors.New(herrors.CodeNotFound, "err.not-found"). //nolint:wrapcheck // shared error form
									With("kind", "owner_request")
}

func errClosed(state string) error {
	return herrors.New(herrors.CodeConflict, "err.request-closed"). //nolint:wrapcheck // shared error form
									With("state", state)
}

// callerOf binds the principal the mux verifier accepted. A run
// token must name tool-hub in its audience, like every run op here.
func callerOf(ctx context.Context) (caller, error) {
	p := httpapi.PrincipalFrom(ctx)
	if p == nil {
		return caller{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if p.Purpose != "run" {
		return caller{}, nil
	}
	if !slices.Contains(p.Aud, "tool-hub") {
		return caller{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	c, err := idv1.ParseRunClaims(p.Payload)
	if err != nil {
		return caller{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return caller{run: true, claims: c}, nil
}

func (s *Server) createRequest(ctx context.Context, r orv1.CreateReq) (orv1.CreateResp, error) {
	var out orv1.CreateResp
	c, err := callerOf(ctx)
	if err != nil {
		return out, err
	}
	return s.create(ctx, c, r)
}

func CreateRunRequest(s *Server, ctx context.Context, claims idv1.RunClaims, r orv1.CreateReq) (orv1.CreateResp, error) {
	r.TTLSec = int64(defaultTTL.Seconds())
	return s.create(ctx, caller{run: true, claims: claims}, r)
}

// The run proves its addressee and BindRequest adds its conversation.
func addressee(c caller, r orv1.CreateReq) (request, error) {
	rec := request{kind: r.Kind, prompt: r.Prompt, options: r.Options}
	if c.run {
		if r.Kind == orv1.KindApproval && c.action == "" {
			return rec, herrors.New(herrors.CodeForbidden, "err.request-kind")
		}
		rec.owner, rec.space = c.claims.Owner, c.claims.Space
		rec.job, rec.run = c.claims.Job, c.claims.Run
		rec.action = c.action
		return rec, nil
	}
	rec.owner, rec.space = r.Owner, r.Space
	rec.channel, rec.external, rec.chat, rec.topic = r.Channel, r.External, r.Chat, r.Topic
	rec.conv = r.Conversation
	if rec.owner == "" || rec.space == "" ||
		(rec.conv == "" && (rec.channel == "" || rec.external == "")) {
		return rec, herrors.New(herrors.CodeInvalid, "err.invalid-arg"). //nolint:wrapcheck // shared error form
											With("leaf", "addressee")
	}
	return rec, nil
}

func (s *Server) create(ctx context.Context, c caller, r orv1.CreateReq) (orv1.CreateResp, error) {
	var out orv1.CreateResp
	if err := orv1.ValidateCreate(r); err != nil {
		return out, err //nolint:wrapcheck // contract error form
	}
	if r.TTLSec > int64(maxTTL.Seconds()) {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg"). //nolint:wrapcheck // shared error form
											With("leaf", "ttl_sec")
	}
	rec, err := addressee(c, r)
	if err != nil {
		return out, err
	}
	if rec.kind == orv1.KindApproval {
		rec.options = orv1.ApprovalOptions
	}
	mode, err := s.deps.Mode.ApprovalsMode(ctx, rec.space)
	if err != nil {
		return out, fmt.Errorf("approvals mode: %w", err)
	}
	if c.human {
		mode = "ask"
	}
	rec.id = "req-" + strings.ToLower(rand.Text())
	now := s.deps.Now()
	rec.deadline = now.Add(time.Duration(r.TTLSec) * time.Second)
	return s.commitRequest(ctx, rec, mode, now, c)
}

// Run requests watch their job even if the runtime never reports the request ID.
func (s *Server) commitRequest(ctx context.Context, rec request, mode string, now time.Time, c caller) (orv1.CreateResp, error) {
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) (orv1.CreateResp, error) { //nolint:wrapcheck // preserve typed refusals from the request transaction
		var out orv1.CreateResp
		existing, handled, err := resolveApproval(ctx, tx, c, now)
		if handled || err != nil {
			return existing, err
		}
		if err := s.m.Create(ctx, tx, clock{s.deps.Now},
			fsm.CreateReq{ID: rec.id, Initial: "pending", Actor: "owner_request",
				Deadline: rec.deadline}); err != nil {
			return out, fmt.Errorf("request create: %w", err)
		}
		if err := insert(ctx, tx, rec); err != nil {
			return out, err
		}
		state := "pending"
		switch {
		case rec.kind == orv1.KindApproval && mode != "ask":
			err = s.autoAnswer(ctx, tx, rec, mode, now)
			state = "answered"
		case rec.run != "":
			err = armEffect(ctx, tx, rec.id, "check-request-job")
		default:
			err = armEffect(ctx, tx, rec.id, "deliver-request")
		}
		return orv1.CreateResp{Request: rec.id, State: state, Deadline: rec.deadline.Unix()}, err
	})
}

func armEffect(ctx context.Context, tx *sql.Tx, id, topic string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO fsm.outbox
		(kind, machine_id, topic, payload) VALUES ('owner_request',$1,$2,$3)`,
		id, topic, id); err != nil {
		return fmt.Errorf("request effect: %w", err)
	}
	return nil
}

func (s *Server) bindRequest(ctx context.Context, r orv1.BindReq) (orv1.BindResp, error) {
	var out orv1.BindResp
	if err := herrors.Require(r.Request != "" && r.Conversation != "",
		"err.invalid-arg"); err != nil {
		return out, err //nolint:wrapcheck // shared error form
	}
	if p := httpapi.PrincipalFrom(ctx); p == nil || p.Purpose != "service" {
		return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return bindTx(ctx, s.db, r, s.deps.Now())
}

func bindTx(ctx context.Context, db *sql.DB, r orv1.BindReq, now time.Time) (orv1.BindResp, error) {
	return store.Transaction(ctx, db, func(tx *sql.Tx) (orv1.BindResp, error) { //nolint:wrapcheck // preserve the binding conflict and not-found codes
		return bindLocked(ctx, tx, r, now)
	})
}

func bindLocked(ctx context.Context, tx *sql.Tx, r orv1.BindReq, now time.Time) (orv1.BindResp, error) {
	var out orv1.BindResp
	var cur, state string
	var deadline sql.NullTime
	err := tx.QueryRowContext(ctx, `SELECT q.conversation,m.state,m.deadline_at
		FROM owner_requests q JOIN fsm.machines m ON m.kind='owner_request' AND m.id=q.id
		WHERE q.id=$1 FOR UPDATE OF m,q`, r.Request).Scan(&cur, &state, &deadline)
	if errors.Is(err, sql.ErrNoRows) {
		return out, errRequestNotFound()
	}
	if err != nil {
		return out, fmt.Errorf("bind lock: %w", err)
	}
	if state != "pending" {
		return out, errClosed(state)
	}
	if !now.Before(deadline.Time) {
		return out, errClosed("expired")
	}
	if cur == r.Conversation {
		return orv1.BindResp{Request: r.Request, State: "pending"}, nil
	}
	if cur != "" {
		return out, herrors.New(herrors.CodeConflict, "err.request-bound")
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE owner_requests SET conversation=$1 WHERE id=$2`,
		r.Conversation, r.Request); err != nil {
		return out, fmt.Errorf("bind write: %w", err)
	}
	if err := armEffect(ctx, tx, r.Request, "deliver-request"); err != nil {
		return out, err
	}
	return orv1.BindResp{Request: r.Request, State: "pending"}, nil
}

// Auto-approval records the mode as the actor and never arms human delivery.
func (s *Server) autoAnswer(ctx context.Context, tx *sql.Tx, rec request, mode string, now time.Time) error {
	hook := func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
		return recordAnswer(ctx, tx, rec.id, "yes", "mode:"+mode)
	}
	err := s.m.Transition(ctx, tx, fsm.Request{
		ID: rec.id, Event: "answer", Actor: "mode:" + mode, At: now}, hook)
	if err != nil {
		return fmt.Errorf("request auto: %w", err)
	}
	return nil
}

func (s *Server) answerable(ctx context.Context, r orv1.AnswerReq) (request, error) {
	rec, err := s.loadFresh(ctx, r.Request)
	if err != nil {
		return rec, err
	}
	if (rec.state != "pending" && !rec.replaysAnswer()) || (rec.state == "pending" && rec.run != "" && rec.turn.Deadline == 0) {
		return rec, errClosed(rec.state)
	}
	owner, err := s.deps.ResolveOwner(ctx, r.Channel, r.External)
	if err != nil {
		return rec, err
	}
	if owner != rec.owner {
		return rec, herrors.New(herrors.CodeForbidden, "err.request-addressee")
	}
	return rec, nil
}

func (s *Server) answerRequest(ctx context.Context, r orv1.AnswerReq) (orv1.AnswerResp, error) {
	var out orv1.AnswerResp
	if err := herrors.Require(r.Request != "" && r.Channel != "" && r.External != "",
		"err.invalid-arg"); err != nil {
		return out, err //nolint:wrapcheck // shared error form
	}
	rec, err := s.answerable(ctx, r)
	if err != nil {
		return out, err
	}
	if rec.replaysAnswer() {
		return rec.answerResponse(), nil
	}
	answer, event, err := orv1.CanonicalAnswer(rec.kind, rec.options, r.Answer)
	if err != nil {
		return out, fmt.Errorf("canonical answer: %w", err)
	}
	transition := fsm.Request{ID: rec.id, Event: event, Actor: r.Channel + "/" + r.External}
	if rec.durable() && answer == "yes" {
		transition.Effects = []fsm.Effect{{Topic: "apply-approved-action", Payload: []byte(rec.id)}}
	}
	err = s.closeRequest(ctx, transition, func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
		return s.recordHumanAnswer(ctx, tx, rec, answer, transition.Actor)
	})
	if err != nil {
		return s.answerConflict(ctx, rec, err)
	}
	state := "answered"
	if event == "deny" {
		state = "denied"
	}
	return orv1.AnswerResp{Request: r.Request, State: state}, nil
}

func (s *Server) recordHumanAnswer(ctx context.Context, tx *sql.Tx, rec request, answer, actor string) error {
	if rec.durable() && !s.deps.Now().Before(rec.deadline) {
		return errClosed("expired")
	}
	return recordAnswer(ctx, tx, rec.id, answer, actor)
}

func (s *Server) answerConflict(ctx context.Context, rec request, err error) (orv1.AnswerResp, error) {
	if !alreadyClosed(err) {
		return orv1.AnswerResp{}, err
	}
	if !rec.durable() {
		return orv1.AnswerResp{}, errClosed(rec.state)
	}
	current, err := s.load(ctx, rec.id)
	if err != nil {
		return orv1.AnswerResp{}, err
	}
	if current.replaysAnswer() {
		return current.answerResponse(), nil
	}
	return orv1.AnswerResp{}, errClosed(current.state)
}

func (s *Server) getRequest(ctx context.Context, r orv1.GetReq) (orv1.GetResp, error) {
	var out orv1.GetResp
	if err := herrors.Require(r.Request != "", "err.invalid-arg"); err != nil {
		return out, err //nolint:wrapcheck // shared error form
	}
	c, err := callerOf(ctx)
	if err != nil {
		return out, err
	}
	rec, err := s.loadFresh(ctx, r.Request)
	if err != nil {
		return out, err
	}
	if c.run && (c.claims.Owner != rec.owner || c.claims.Space != rec.space) {
		return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	state, outcome := rec.jobOutcome()
	return orv1.GetResp{Request: rec.id, Kind: rec.kind, Owner: rec.owner,
		Space: rec.space, State: state, Answer: rec.answer, Outcome: outcome,
		Deadline: rec.deadline.Unix()}, nil
}

// loadFresh reconciles a pending request before a read, answer or delivery.
func (s *Server) loadFresh(ctx context.Context, id string) (request, error) {
	rec, err := s.load(ctx, id)
	if err != nil || rec.state != "pending" {
		return rec, err
	}
	if rec.run != "" && s.deps.Now().Before(rec.deadline) {
		rec.turn, err = s.deps.RequestTurn(ctx, tv1.RequestTurnReq{Job: rec.job, Run: rec.run, Request: id, Durable: rec.durable()})
		if err != nil {
			return rec, fmt.Errorf("request turn: %w", err)
		}
		if at := time.Unix(rec.turn.Deadline, 0); rec.turn.Deadline > 0 && at.Before(rec.deadline) {
			rec.deadline = at
		}
	}
	if !rec.turn.Done && s.deps.Now().Before(rec.deadline) {
		return rec, nil
	}
	err = s.closeRequest(ctx, fsm.Request{ID: id, Event: "expire", Actor: "owner_request"}, nil)
	if err != nil && !alreadyClosed(err) {
		return rec, err
	}
	return s.load(ctx, id)
}

func alreadyClosed(err error) bool {
	return errors.Is(err, fsm.ErrBadTransition) || errors.Is(err, fsm.ErrStale)
}

func (s *Server) closeRequest(ctx context.Context, r fsm.Request, hook fsm.Hook) error {
	r.At = s.deps.Now()
	r.Effects = append(r.Effects, fsm.Effect{Topic: "retract-request", Payload: []byte(r.ID)})
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // preserve the CAS conflict and shared request error
		if err := s.m.Transition(ctx, tx, r, hook); err != nil {
			return fmt.Errorf("request %s: %w", r.Event, err)
		}
		return nil
	})
}

func retractOnFinal(ctx context.Context, tx *sql.Tx, ch fsm.Change) error {
	return armEffect(ctx, tx, ch.ID, "retract-request")
}

type clock struct{ now func() time.Time }

func (c clock) Now() time.Time { return c.now() }
