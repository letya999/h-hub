package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

var secretPattern = regexp.MustCompile(`(?i)(cred://|-----BEGIN [A-Z ]*PRIVATE KEY-----|\b(?:gh[pousr]_|github_pat_|sk-(?:proj-)?|xox[baprs]-|AKIA)[a-z0-9_-]{12,}|\bbearer\s+\S{8,}|(?:password|passwd|secret|token|api[_ -]?key|пароль)\s*[:=]\s*\S+|://[^\s:/]+:[^\s/@]+@|\b[0-9]{7,12}:[a-z0-9_-]{25,})`)

type proposal struct {
	mv1.StageReq
	ID, Base, Before, Hash, Approval, State string
	Deadline                                time.Time
	ApplyBy                                 sql.NullTime
}

func (s *Server) stage(ctx context.Context, req mv1.StageReq, key string) (mv1.Proposal, error) {
	if !req.Valid(key) {
		return mv1.Proposal{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if secretPattern.MatchString(req.Text) || secretPattern.MatchString(req.Summary) {
		return mv1.Proposal{}, herrors.New(herrors.CodeForbidden, "err.memory-sensitive")
	}
	id := digest(req.Owner + "\x00" + req.Space + "\x00" + req.Job + "\x00" + key)
	p, err := store.Transaction(ctx, s.db, func(tx *sql.Tx) (proposal, error) {
		if err := lockVaultWrites(ctx, tx, req.Scope); err != nil {
			return proposal{}, err
		}
		if err := refuseErasedSource(ctx, tx, req); err != nil {
			return proposal{}, err
		}
		existing, err := loadProposal(ctx, tx, id)
		if err == nil {
			return matchStage(existing, req)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return proposal{}, err
		}
		return s.stageNew(ctx, tx, proposal{StageReq: req, ID: id, Deadline: s.clock.Now().Add(approvalTTL).UTC().Truncate(time.Microsecond)})
	})
	if err != nil {
		return mv1.Proposal{}, fmt.Errorf("stage memory record: %w", err)
	}
	return s.preview(ctx, p)
}

func matchStage(p proposal, req mv1.StageReq) (proposal, error) {
	if req.Kind == mv1.Remember {
		return matchRemember(p, req)
	}
	if req.Kind == mv1.Add || req.Kind == mv1.Capture {
		req.Entry = p.Entry
	}
	if req.Kind == mv1.Purge {
		req.Entry, req.Text = p.Entry, p.Text
	}
	req.Path = p.Path
	if p.StageReq != req || p.State != "staged" {
		return proposal{}, herrors.New(herrors.CodeConflict, "err.request-closed")
	}
	return p, nil
}

func (s *Server) stageNew(ctx context.Context, tx *sql.Tx, p proposal) (proposal, error) {
	req := p.StageReq
	if err := s.vault.prepareProposal(ctx, tx, &p); err != nil {
		return p, err
	}
	hash, err := bindingDigest(p)
	if err != nil {
		return p, err
	}
	p.Hash = hash
	res, err := insertIntent(ctx, tx, p)
	if err != nil {
		return p, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return p, fmt.Errorf("stage proposal rows: %w", err)
	}
	if n == 0 {
		existing, err := loadProposal(ctx, tx, p.ID)
		if err != nil {
			return p, err
		}
		return matchStage(existing, req)
	}
	if err := s.m.Create(ctx, tx, s.clock, fsm.CreateReq{ID: p.ID, Initial: "staged", Actor: "tool-hub", Deadline: p.Deadline}); err != nil {
		return p, fmt.Errorf("create proposal machine: %w", err)
	}
	return p, nil
}

func insertIntent(ctx context.Context, tx *sql.Tx, p proposal) (sql.Result, error) {
	limits, err := json.Marshal(p.Limits)
	if err != nil {
		return nil, fmt.Errorf("marshal memory limits: %w", err)
	}
	proof, err := json.Marshal(p.Candidate)
	if err != nil {
		return nil, fmt.Errorf("marshal candidate proof: %w", err)
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO memory_intents
		(id,owner,space,job,run,kind,entry,body,base,before_revision,hash,deadline,file_path,summary,limits,candidate_proof,destination,source_conversation,purge_source)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19) ON CONFLICT(id) DO NOTHING`,
		p.ID, p.Owner, p.Space, p.Job, p.Run, p.Kind, p.Entry, p.Text, p.Base, p.Before, p.Hash, p.Deadline, p.Path, p.Summary, limits, proof, p.To, p.Origin, p.Source)
	if err != nil {
		return nil, fmt.Errorf("stage proposal: %w", err)
	}
	return res, nil
}

func (v *vaultStorage) prepareProposal(ctx context.Context, tx *sql.Tx, p *proposal) error {
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT revision FROM memory_scopes WHERE owner=$1 AND space=$2),'')`, p.Owner, p.Space).Scan(&p.Base); err != nil {
		return fmt.Errorf("get vault base: %w", err)
	}
	if p.Kind == mv1.Purge {
		return prepareSourcePurge(ctx, tx, p)
	}
	switch {
	case namedAppend(*p):
		if err := setNamedEntry(ctx, tx, p); err != nil {
			return err
		}
	case p.Entry == "":
		p.Entry = p.ID
	default:
		if err := currentRevision(ctx, tx, p); err != nil {
			return err
		}
	}
	if p.Kind == mv1.Forget || p.Kind == mv1.Compact {
		return nil
	}
	previous, err := previousFact(ctx, tx, *p)
	if err != nil {
		return err
	}
	return v.prepareFiles(*p, previous)
}

func setNamedEntry(ctx context.Context, tx *sql.Tx, p *proposal) error {
	entry := factID(p.Path, p.Text)
	err := tx.QueryRowContext(ctx, `WITH current AS (
		SELECT DISTINCT ON (entry) entry,file_path,hash,kind FROM memory_facts
		WHERE owner=$1 AND space=$2 ORDER BY entry,sequence DESC
	) SELECT COALESCE(
		(SELECT entry FROM current WHERE file_path=$3 AND hash=$4 AND kind<>'forget' ORDER BY entry LIMIT 1),
		(SELECT $6 WHERE EXISTS (SELECT 1 FROM current WHERE entry=$5 AND file_path<>$3 AND kind<>'forget')),$5)`,
		p.Owner, p.Space, p.Path, digest(p.Text), entry, p.ID).Scan(&p.Entry)
	if err != nil {
		return fmt.Errorf("resolve stable memory entry: %w", err)
	}
	return nil
}

func bindingDigest(p proposal) (string, error) {
	p.Hash, p.Approval, p.State = "", "", ""
	p.ApplyBy = sql.NullTime{}
	p.Deadline = p.Deadline.UTC()
	encoded, err := json.Marshal(p)
	if err != nil {
		return "", fmt.Errorf("encode proposal binding: %w", err)
	}
	return digest(string(encoded)), nil
}

func currentRevision(ctx context.Context, tx *sql.Tx, p *proposal) error {
	var kind string
	err := tx.QueryRowContext(ctx, `SELECT id,kind,file_path FROM memory_facts WHERE owner=$1 AND space=$2 AND entry=$3 ORDER BY sequence DESC LIMIT 1`, p.Owner, p.Space, p.Entry).Scan(&p.Before, &kind, &p.Path)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && kind == mv1.Forget) {
		return herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if err != nil {
		return fmt.Errorf("load previous memory revision: %w", err)
	}
	if p.Path != "" && p.Kind == mv1.Replace && !validText(p.Text, 280) {
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return nil
}

func loadProposal(ctx context.Context, tx *sql.Tx, id string) (proposal, error) {
	var p proposal
	var limits, proof []byte
	err := tx.QueryRowContext(ctx, `SELECT p.id,p.owner,p.space,p.job,p.run,p.kind,p.entry,p.body,p.base,p.before_revision,
		p.hash,p.deadline,COALESCE(p.approval,''),m.state,m.deadline_at,p.file_path,p.summary,p.limits,p.candidate_proof,p.destination,p.source_conversation,p.purge_source FROM memory_intents p
		JOIN fsm.machines m ON m.kind='memory_proposal' AND m.id=p.id WHERE p.id=$1`, id).Scan(
		&p.ID, &p.Owner, &p.Space, &p.Job, &p.Run, &p.Kind, &p.Entry, &p.Text, &p.Base, &p.Before, &p.Hash, &p.Deadline, &p.Approval, &p.State, &p.ApplyBy, &p.Path, &p.Summary, &limits, &proof, &p.To, &p.Origin, &p.Source)
	if err != nil {
		return p, fmt.Errorf("load memory proposal: %w", err)
	}
	if err := json.Unmarshal(limits, &p.Limits); err != nil {
		return p, fmt.Errorf("decode memory limits: %w", err)
	}
	if err := json.Unmarshal(proof, &p.Candidate); err != nil {
		return p, fmt.Errorf("decode candidate proof: %w", err)
	}
	return p, nil
}

func (s *Server) preview(ctx context.Context, p proposal) (mv1.Proposal, error) {
	out := mv1.Proposal{ID: p.ID, Hash: p.Hash, After: p.Text, Deadline: p.Deadline.Unix(),
		Path: p.Path, To: p.To, Summary: p.Summary, BaseRevision: p.Before}
	if p.Kind == mv1.Purge {
		return previewPurge(s, p, out)
	}
	if p.Before == "" {
		return out, nil
	}
	r := revisionFile{Scope: p.Scope, id: p.Before, entry: p.Entry, path: p.Path}
	if err := s.db.QueryRowContext(ctx, `SELECT hash,vault_commit FROM memory_facts WHERE id=$1`, p.Before).Scan(&r.hash, &r.commit); err != nil {
		return out, fmt.Errorf("load preview hash: %w", err)
	}
	var err error
	out.Before, err = s.vault.readVaultRevision(r)
	if p.Kind == mv1.Move {
		out.Path = revisionPath(r)
	}
	return out, err
}
