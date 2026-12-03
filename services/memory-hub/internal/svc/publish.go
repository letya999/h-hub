package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"syscall"
	"time"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

var uncertainWrite = herrors.New(herrors.CodeUncertain, "err.memory-uncertain")
var staleWrite = herrors.New(herrors.CodeConflict, "err.memory-stale")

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
	if _, err := tx.ExecContext(ctx, `INSERT INTO memory_scopes(owner,space) VALUES($1,$2) ON CONFLICT DO NOTHING`, req.Owner, req.Space); err != nil {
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
		return p, staleWrite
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
	if err := lockVaultWrites(ctx, tx, scope); err != nil {
		return "", err
	}
	var head string
	if err := tx.QueryRowContext(ctx, `SELECT revision FROM memory_scopes WHERE owner=$1 AND space=$2 FOR UPDATE`, scope.Owner, scope.Space).Scan(&head); err != nil {
		return "", fmt.Errorf("lock vault head: %w", err)
	}
	return head, nil
}

func lockVaultWrites(ctx context.Context, tx *sql.Tx, scope mv1.Scope) error {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, vaultName(scope)); err != nil {
		return fmt.Errorf("serialize memory vault writers: %w", err)
	}
	return nil
}

func (s *Server) beginPublication(ctx context.Context, tx *sql.Tx, p proposal, approval string) error {
	var active string
	err := tx.QueryRowContext(ctx, `SELECT m.state FROM memory_intents p JOIN fsm.machines m
		ON m.kind='memory_proposal' AND m.id=p.id WHERE p.owner=$1 AND p.space=$2 AND m.state='publishing' LIMIT 1`, p.Owner, p.Space).Scan(&active)
	if err == nil {
		return herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("check active publication: %w", err)
	}
	r := fsm.Request{ID: p.ID, Event: "approve", Actor: "tool-hub", At: s.clock.Now(), Effects: []fsm.Effect{{Topic: "publish-memory-file", Payload: []byte(p.ID)}}}
	hook := func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
		if _, err := tx.ExecContext(ctx, `UPDATE memory_intents SET approval=$1 WHERE id=$2`, approval, p.ID); err != nil {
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
	if errors.Is(err, staleWrite) {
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
		return mv1.PublishResp{}, staleWrite
	}
	return result(p), nil
}

func recoverPublications(ctx context.Context, s *Server) error {
	ids, err := pendingPublications(ctx, s.db)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := s.apply(ctx, id); err != nil && !errors.Is(err, staleWrite) {
			return err
		}
	}
	return nil
}

func pendingPublications(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM fsm.machines WHERE kind=$1 AND state='publishing' ORDER BY id`, proposalKind)
	if err != nil {
		return nil, fmt.Errorf("list pending memory receipts: %w", err)
	}
	defer rows.Close() //nolint:errcheck // row errors reported at end of iteration
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan pending memory receipt: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read pending memory receipts: %w", err)
	}
	return ids, nil
}

func (s *Server) install(ctx context.Context, tx *sql.Tx, id string) (proposal, error) {
	p, err := loadProposal(ctx, tx, id)
	if err != nil {
		return p, err
	}
	unlock := s.vault.lockWriter(p.Scope)
	defer unlock()
	head, err := lockVault(ctx, tx, p.Scope)
	if err != nil {
		return p, err
	}
	p, err = loadProposal(ctx, tx, id)
	if err != nil || p.State != "publishing" {
		return p, err
	}
	commit, event, err := s.installEvent(ctx, tx, p, head)
	if err != nil {
		return p, err
	}
	hook := fsm.Hook(clearMemoryBody)
	if event == "apply" {
		hook = func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error { return commitRevision(ctx, tx, p, commit) }
	}
	if err := s.m.Transition(ctx, tx, fsm.Request{ID: id, Event: event, Actor: "memory-hub", At: s.clock.Now()}, hook); err != nil {
		return p, fmt.Errorf("finish memory publication: %w", err)
	}
	if event == "apply" {
		p.State = "published"
	} else {
		p.State = "stale"
	}
	return p, nil
}

func (s *Server) installEvent(ctx context.Context, tx *sql.Tx, p proposal, head string) (string, string, error) {
	if head != p.Base {
		return "", "stale", nil
	}
	if requiresVaultSwap(p.Kind) {
		s.vault.snapshots.retire(p.Scope)
		recovered, err := s.vault.recoverErasure(p)
		if err != nil || recovered.Commit != "" {
			return recovered.Commit, "apply", err
		}
	}
	if !s.clock.Now().Before(p.ApplyBy.Time) {
		current, err := s.vault.currentVaultHead(p.Scope)
		if err != nil {
			return "", "", err
		}
		if current.Operation != p.ID {
			return "", "stale", nil
		}
	}
	if p.Kind == mv1.Compact {
		return compactEvent(s, p)
	}
	return s.commitMemoryFiles(ctx, tx, p)
}

func (s *Server) commitMemoryFiles(ctx context.Context, tx *sql.Tx, p proposal) (string, string, error) {
	at := p.ApplyBy.Time.Add(-mv1.PublicationWindow)
	if p.Kind == mv1.Purge {
		commit, err := applySourcePurge(&s.vault, p, at)
		return commit.Commit, "apply", err
	}
	before, err := previousFact(ctx, tx, p)
	if err != nil {
		return "", "", err
	}
	commit, err := s.vault.writeVaultRevision(p, at, before)
	if err != nil {
		return "", "", err
	}
	if p.Kind == mv1.Forget {
		commit, err = s.vault.eraseHistory(p, commit, at)
	}
	return commit.Commit, "apply", err
}

func requiresVaultSwap(kind string) bool {
	return kind == mv1.Forget || kind == mv1.Compact || kind == mv1.Purge
}

func compactEvent(s *Server, p proposal) (string, string, error) {
	current, err := s.vault.currentVaultHead(p.Scope)
	if err != nil {
		return "", "", err
	}
	compacted, err := s.vault.eraseHistory(p, current, s.clock.Now())
	return compacted.Commit, "apply", err
}

func previousFact(ctx context.Context, tx *sql.Tx, p proposal) (string, error) {
	if p.Before == "" {
		return "", nil
	}
	var hash string
	if err := tx.QueryRowContext(ctx, `SELECT hash FROM memory_facts WHERE id=$1`, p.Before).Scan(&hash); err != nil {
		return "", fmt.Errorf("read previous fact hash: %w", err)
	}
	return hash, nil
}

func result(p proposal) mv1.PublishResp {
	return mv1.PublishResp{Entry: p.Entry, Revision: p.ID, Erased: p.Kind == mv1.Forget || p.Kind == mv1.Purge, Purged: p.Kind == mv1.Purge}
}

func commitRevision(ctx context.Context, tx *sql.Tx, p proposal, commit string) error {
	if p.Kind == mv1.Forget {
		if err := recordErasure(ctx, tx, p, commit); err != nil {
			return err
		}
	}
	switch p.Kind {
	case mv1.Purge:
		if err := commitPurge(ctx, tx, p, commit); err != nil {
			return err
		}
	case mv1.Compact:
		if err := repointFacts(ctx, tx, p, commit); err != nil {
			return err
		}
	default:
		if err := insertMemoryFact(ctx, tx, p, commit); err != nil {
			return err
		}
	}
	if err := recordCandidate(ctx, tx, p); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE memory_scopes SET revision=$1,head_commit=$2 WHERE owner=$3 AND space=$4`, p.ID, commit, p.Owner, p.Space); err != nil {
		return fmt.Errorf("advance vault head: %w", err)
	}
	return clearMemoryBody(ctx, tx, fsm.Change{ID: p.ID})
}

func insertMemoryFact(ctx context.Context, tx *sql.Tx, p proposal, commit string) error {
	hash := digest(p.Text)
	if p.Kind == mv1.Move {
		p.Path = p.To
		if err := tx.QueryRowContext(ctx, `SELECT hash,job,run,source_conversation FROM memory_facts WHERE id=$1`, p.Before).Scan(&hash, &p.Job, &p.Run, &p.Origin); err != nil {
			return fmt.Errorf("read moved memory provenance: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO memory_facts(id,owner,space,entry,hash,job,run,kind,vault_commit,file_path,recorded_at,expires_at,source_conversation)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,CASE WHEN $10 LIKE 'inbox/%' AND $12>0 THEN $11::timestamptz+$12*interval '1 day' END,$13)`,
		p.ID, p.Owner, p.Space, p.Entry, hash, p.Job, p.Run, p.Kind, commit, p.Path, p.Deadline.Add(-approvalTTL), p.Limits.InboxDays, p.Origin); err != nil {
		return fmt.Errorf("record memory revision: %w", err)
	}
	return nil
}

func recordCandidate(ctx context.Context, tx *sql.Tx, p proposal) error {
	if p.Candidate.Topic == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO memory_candidates(revision,topic,summary,source_quote_hash)
		VALUES($1,$2,$3,$4)`, p.ID, p.Candidate.Topic, p.Candidate.Summary, p.Candidate.QuoteHash)
	if err != nil {
		return fmt.Errorf("record candidate source proof: %w", err)
	}
	return nil
}

func (v *vaultStorage) readImport(id, hash string) (string, error) {
	if !mv1.ValidRevision(id) {
		return "", uncertainWrite
	}
	data, err := store.ReadBoundedFile(v.root, id+".md", mv1.MaxText, true)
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
