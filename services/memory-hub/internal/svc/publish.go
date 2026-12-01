package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"syscall"
	"time"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

var uncertainWrite = herrors.New(herrors.CodeUncertain, "err.memory-uncertain")

func (s *Server) publish(ctx context.Context, req mv1.PublishReq, key string) (mv1.PublishResp, error) {
	if !req.Valid(key) {
		return mv1.PublishResp{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	p, err := store.Transaction(ctx, s.db, func(tx *sql.Tx) (proposal, error) { return s.reserve(ctx, tx, req) })
	if err != nil {
		return mv1.PublishResp{}, fmt.Errorf("publish memory: %w", err)
	}
	if p.State == "published" {
		return result(p), nil
	}
	return s.apply(ctx, p.ID)
}

func (s *Server) reserve(ctx context.Context, tx *sql.Tx, req mv1.PublishReq) (proposal, error) {
	if _, err := tx.ExecContext(ctx, `INSERT INTO vault_heads(owner,space) VALUES($1,$2) ON CONFLICT DO NOTHING`, req.Owner, req.Space); err != nil {
		return proposal{}, fmt.Errorf("ensure vault head: %w", err)
	}
	head, err := lockVault(ctx, tx, req.Scope)
	if err != nil {
		return proposal{}, err
	}
	p, err := loadProposal(ctx, tx, req.Proposal)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !p.matches(req)) {
		return p, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if err != nil {
		return p, err
	}
	if p.Approval == req.Approval {
		if p.State == "publishing" || p.State == "published" {
			return p, nil
		}
		return p, uncertainWrite
	}
	if err := checkNewPublication(p, req, head, s.clock.Now()); err != nil {
		return p, err
	}
	return p, s.beginPublication(ctx, tx, p, req.Approval)
}

func (p proposal) matches(req mv1.PublishReq) bool {
	return p.Scope == req.Scope && p.Job == req.Job && p.Hash == req.Hash
}

func checkNewPublication(p proposal, req mv1.PublishReq, head string, now time.Time) error {
	if req.ExistingOnly {
		return herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	if p.State != "staged" || head != p.Base || !now.Before(p.Deadline) || !now.Before(time.Unix(req.StartBy, 0)) {
		return herrors.New(herrors.CodeConflict, "err.memory-stale")
	}
	if hash, err := bindingDigest(p); err != nil || hash != p.Hash {
		if err != nil {
			return err
		}
		return herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return nil
}

func lockVault(ctx context.Context, tx *sql.Tx, scope mv1.Scope) (string, error) {
	var head string
	if err := tx.QueryRowContext(ctx, `SELECT revision FROM vault_heads WHERE owner=$1 AND space=$2 FOR UPDATE`, scope.Owner, scope.Space).Scan(&head); err != nil {
		return "", fmt.Errorf("lock vault head: %w", err)
	}
	return head, nil
}

func (s *Server) beginPublication(ctx context.Context, tx *sql.Tx, p proposal, approval string) error {
	var active string
	err := tx.QueryRowContext(ctx, `SELECT m.state FROM memory_proposals p JOIN fsm.machines m
		ON m.kind='memory_proposal' AND m.id=p.id WHERE p.owner=$1 AND p.space=$2 AND m.state IN ('publishing','uncertain') LIMIT 1`, p.Owner, p.Space).Scan(&active)
	if err == nil {
		if active == "uncertain" {
			return uncertainWrite
		}
		return herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("check active publication: %w", err)
	}
	r := fsm.Request{ID: p.ID, Event: "approve", Actor: "tool-hub", At: s.clock.Now(), Effects: []fsm.Effect{{Topic: "publish-memory-file", Payload: []byte(p.ID)}}}
	hook := func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
		if _, err := tx.ExecContext(ctx, `UPDATE memory_proposals SET approval=$1 WHERE id=$2`, approval, p.ID); err != nil {
			return fmt.Errorf("bind memory approval: %w", err)
		}
		return nil
	}
	if err := s.m.Transition(ctx, tx, r, hook); err != nil {
		return fmt.Errorf("reserve memory publication: %w", err)
	}
	return nil
}

func (s *Server) applyEffect(ctx context.Context, e fsm.OutEffect) error {
	if e.Topic != "publish-memory-file" {
		return fmt.Errorf("unknown memory effect %q", e.Topic)
	}
	_, err := s.apply(ctx, e.MachineID)
	if errors.Is(err, uncertainWrite) {
		return nil
	}
	return err
}

func (s *Server) apply(ctx context.Context, id string) (mv1.PublishResp, error) {
	p, err := store.Transaction(ctx, s.db, func(tx *sql.Tx) (proposal, error) { return s.install(ctx, tx, id) })
	if err != nil {
		return mv1.PublishResp{}, fmt.Errorf("publish memory: %w", err)
	}
	if p.State != "published" {
		return mv1.PublishResp{}, uncertainWrite
	}
	return result(p), nil
}

func (s *Server) install(ctx context.Context, tx *sql.Tx, id string) (proposal, error) {
	p, err := loadProposal(ctx, tx, id)
	if err != nil {
		return p, err
	}
	head, err := lockVault(ctx, tx, p.Scope)
	if err != nil {
		return p, err
	}
	p, err = loadProposal(ctx, tx, id)
	if err != nil || p.State != "publishing" {
		return p, err
	}
	event, err := s.installEvent(p, head)
	if err != nil {
		return p, err
	}
	var hook fsm.Hook
	if event == "apply" {
		hook = func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error { return commitRevision(ctx, tx, p) }
	}
	if err := s.m.Transition(ctx, tx, fsm.Request{ID: id, Event: event, Actor: "memory-hub", At: s.clock.Now()}, hook); err != nil {
		return p, fmt.Errorf("finish memory publication: %w", err)
	}
	if event == "apply" {
		p.State = "published"
	} else {
		p.State = "uncertain"
	}
	return p, nil
}

func (s *Server) installEvent(p proposal, head string) (string, error) {
	if head != p.Base || !s.clock.Now().Before(p.ApplyBy.Time) {
		return "uncertain", nil
	}
	if err := s.installFile(p); err != nil {
		if errors.Is(err, uncertainWrite) {
			return "uncertain", nil
		}
		return "", err
	}
	if !s.clock.Now().Before(p.ApplyBy.Time) {
		return "uncertain", nil
	}
	return "apply", nil
}

func result(p proposal) mv1.PublishResp { return mv1.PublishResp{Entry: p.Entry, Revision: p.ID} }

func commitRevision(ctx context.Context, tx *sql.Tx, p proposal) error {
	terms, length := tokenize(p.Text)
	if _, err := tx.ExecContext(ctx, `INSERT INTO memory_revisions(id,owner,space,entry,hash,job,run,kind,length)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, p.ID, p.Owner, p.Space, p.Entry, digest(p.Text), p.Job, p.Run, p.Kind, length); err != nil {
		return fmt.Errorf("record memory revision: %w", err)
	}
	if err := indexTerms(ctx, tx, p.ID, terms); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE vault_heads SET revision=$1 WHERE owner=$2 AND space=$3`, p.ID, p.Owner, p.Space); err != nil {
		return fmt.Errorf("advance vault head: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE memory_proposals SET body='' WHERE id=$1`, p.ID); err != nil {
		return fmt.Errorf("retire staged memory body: %w", err)
	}
	return nil
}

func (s *Server) installFile(p proposal) error {
	if _, err := s.readRevision(p.ID, digest(p.Text)); err == nil {
		return store.SyncDirectory(s.vault, ".") //nolint:wrapcheck // store identifies directory durability failures
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return store.WriteAtomicFile(s.vault, p.ID+".md", []byte(p.Text), 0600) //nolint:wrapcheck // store identifies the publication boundary that failed
}

func (s *Server) readRevision(id, hash string) (string, error) {
	if !mv1.ValidRevision(id) {
		return "", uncertainWrite
	}
	data, err := store.ReadBoundedFile(s.vault, id+".md", mv1.MaxText, true)
	if errors.Is(err, store.ErrFileKind) || errors.Is(err, store.ErrFileSize) || errors.Is(err, syscall.ELOOP) {
		return "", uncertainWrite
	}
	if err != nil {
		return "", fmt.Errorf("read memory revision: %w", err)
	}
	if digest(string(data)) != hash {
		return "", uncertainWrite
	}
	return string(data), nil
}
