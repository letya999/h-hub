package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func recordErasure(ctx context.Context, tx *sql.Tx, p proposal, commit string) error {
	if err := recordErasureFacts(ctx, tx, p, []string{p.Entry}); err != nil {
		return err
	}
	return repointFacts(ctx, tx, p, commit)
}

func recordErasureFacts(ctx context.Context, tx *sql.Tx, p proposal, entries []string) error {
	raw, err := json.Marshal(entries)
	if err != nil {
		return fmt.Errorf("encode erased memory entries: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO memory_erasures(owner,space,run_hash,line_hash,operation)
		SELECT owner,space,encode(sha256(convert_to(run,'UTF8')),'hex'),hash,$4
		FROM memory_facts WHERE owner=$1 AND space=$2 AND entry IN (SELECT jsonb_array_elements_text($3::jsonb)) ON CONFLICT DO NOTHING`,
		p.Owner, p.Space, raw, p.ID); err != nil {
		return fmt.Errorf("record erased memory provenance: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM memory_candidates c USING memory_facts r
		WHERE c.revision=r.id AND r.owner=$1 AND r.space=$2 AND r.entry IN (SELECT jsonb_array_elements_text($3::jsonb))`, p.Owner, p.Space, raw); err != nil {
		return fmt.Errorf("erase candidate metadata: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE memory_intents SET body='', summary='', candidate_proof='{}'
		WHERE owner=$1 AND space=$2 AND entry IN (SELECT jsonb_array_elements_text($3::jsonb))`, p.Owner, p.Space, raw); err != nil {
		return fmt.Errorf("erase memory proposal content: %w", err)
	}
	return nil
}

func repointFacts(ctx context.Context, tx *sql.Tx, p proposal, commit string) error {
	if _, err := tx.ExecContext(ctx, `WITH current AS (
		SELECT DISTINCT ON (entry) id,kind FROM memory_facts WHERE owner=$1 AND space=$2
		AND entry<>$3 ORDER BY entry,sequence DESC
	) UPDATE memory_facts r SET vault_commit=$4 FROM current c WHERE r.id=c.id AND c.kind<>'forget'`,
		p.Owner, p.Space, p.Entry, commit); err != nil {
		return fmt.Errorf("bind live facts to compacted Git commit: %w", err)
	}
	return nil
}

func erasedRun(ctx context.Context, db *sql.DB, req mv1.ExtractReq) (bool, error) {
	var erased bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM memory_erasures WHERE owner=$1 AND space=$2
		AND ((run_hash=$3 AND line_hash<>'conversation') OR (run_hash=$4 AND line_hash='conversation')))`,
		req.Owner, req.Space, digest(req.Run), digest(req.Origin)).Scan(&erased); err != nil {
		return false, fmt.Errorf("check erased extraction run: %w", err)
	}
	return erased, nil
}

func refuseErasedSource(ctx context.Context, tx *sql.Tx, r mv1.StageReq) error {
	if r.Kind != mv1.Remember {
		return nil
	}
	var erased bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM memory_erasures WHERE owner=$1 AND space=$2 AND (
		(run_hash=$3 AND (line_hash='run' OR line_hash=$4 OR ($5 AND line_hash<>'conversation')))
		OR (run_hash=$6 AND line_hash='conversation')))`,
		r.Owner, r.Space, digest(r.Run), digest(r.Text), r.Candidate.Topic != "", digest(r.Origin)).Scan(&erased); err != nil {
		return fmt.Errorf("check erased memory source: %w", err)
	}
	if erased {
		return herrors.New(herrors.CodeForbidden, "err.memory-erased")
	}
	return nil
}
