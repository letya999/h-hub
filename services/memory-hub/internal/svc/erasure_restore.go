package svc

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	"github.com/letya999/h-hub/shared/store"
)

func replayErasures(ctx context.Context, s *Server) error {
	if err := mergeErasureLedger(ctx, s.db); err != nil {
		return err
	}
	for {
		target, err := nextRestoredErasure(ctx, s.db)
		if err != nil || target.Entry == "" {
			return err
		}
		if err := reapplyErasure(ctx, s, target); err != nil {
			return err
		}
	}
}

func mergeErasureLedger(ctx context.Context, db *sql.DB) error {
	_, err := store.Transaction(ctx, db, func(tx *sql.Tx) (struct{}, error) {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT to_regclass('public.memory_restore_erasures') IS NOT NULL`).Scan(&exists); err != nil {
			return struct{}{}, fmt.Errorf("discover trusted erasure evidence: %w", err)
		}
		if !exists {
			return struct{}{}, nil
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO memory_erasures(owner,space,run_hash,line_hash,operation)
			SELECT owner,space,run_hash,line_hash,operation FROM memory_restore_erasures ON CONFLICT DO NOTHING`); err != nil {
			return struct{}{}, fmt.Errorf("merge trusted erasure evidence: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DROP TABLE memory_restore_erasures`); err != nil {
			return struct{}{}, fmt.Errorf("retire staged erasure evidence: %w", err)
		}
		return struct{}{}, nil
	})
	if err != nil {
		return fmt.Errorf("restore erasure ledger: %w", err)
	}
	return nil
}

type restoredErasure struct {
	mv1.Scope
	Entry     string
	Operation string
}

func nextRestoredErasure(ctx context.Context, db *sql.DB) (restoredErasure, error) {
	var r restoredErasure
	err := db.QueryRowContext(ctx, `WITH current AS (
		SELECT DISTINCT ON (owner,space,entry) owner,space,entry,kind
		FROM memory_facts ORDER BY owner,space,entry,sequence DESC
	) SELECT c.owner,c.space,c.entry,e.operation FROM current c
	JOIN memory_facts f ON f.owner=c.owner AND f.space=c.space AND f.entry=c.entry
	JOIN memory_erasures e ON e.owner=c.owner AND e.space=c.space AND (
		(e.line_hash='conversation' AND e.run_hash=encode(sha256(convert_to(f.source_conversation,'UTF8')),'hex'))
		OR ((e.line_hash='run' OR e.line_hash=f.hash) AND e.run_hash=encode(sha256(convert_to(f.run,'UTF8')),'hex')))
	WHERE c.kind<>'forget' ORDER BY c.owner,c.space,c.entry LIMIT 1`).Scan(&r.Owner, &r.Space, &r.Entry, &r.Operation)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return r, fmt.Errorf("identify facts erased since the snapshot: %w", err)
	}
	return r, nil
}

func reapplyErasure(ctx context.Context, s *Server, target restoredErasure) error {
	run := "restore-" + target.Operation
	key := digest(run + "\x00" + target.Entry + "\x00" + rand.Text())
	change := mv1.Change{Kind: mv1.Forget, Entry: target.Entry}
	draft, err := s.stage(ctx, mv1.StageReq{Scope: target.Scope, Change: change, Job: "restore-erasure", Run: run}, key)
	if err != nil {
		return err
	}
	_, err = s.publish(ctx, mv1.PublishReq{Scope: target.Scope, Job: "restore-erasure", Proposal: draft.ID,
		Hash: draft.Hash, Approval: key, StartBy: s.clock.Now().Add(mv1.StartWithin).Unix()}, key)
	return err
}
