package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
)

type terminalSessionRow struct {
	id, owner, space, worker, generation, digest string
	cursor                                       uint64
	open                                         bool
}

func saveTerminalSession(s *Server, ctx context.Context, c toolCall, target terminalWorker, raw json.RawMessage) error {
	var res wv1.ExecResp
	if err := json.Unmarshal(raw, &res); err != nil {
		return fmt.Errorf("decode terminal session result: %w", err)
	}
	if res.Session == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO terminal_sessions
		(id,owner,space,worker,generation,digest,cursor) VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (id) DO UPDATE SET cursor=EXCLUDED.cursor, open=true`,
		res.Session, c.claims.Owner, c.claims.Space, target.worker.Worker, target.worker.Generation, c.specDigest, res.Cursor)
	if err != nil {
		return fmt.Errorf("save terminal session: %w", err)
	}
	return nil
}

func loadTerminalSession(s *Server, ctx context.Context, c toolCall, id string) (terminalSessionRow, error) {
	var row terminalSessionRow
	err := s.db.QueryRowContext(ctx, `SELECT id,owner,space,worker,generation,digest,cursor,open
		FROM terminal_sessions WHERE id=$1`, id).Scan(&row.id, &row.owner, &row.space,
		&row.worker, &row.generation, &row.digest, &row.cursor, &row.open)
	if errors.Is(err, sql.ErrNoRows) {
		return row, errUnknownTerminalSession
	}
	if err != nil {
		return row, fmt.Errorf("read terminal session: %w", err)
	}
	if !auth.CanAct(auth.Scope{Owner: c.claims.Owner, Space: c.claims.Space}, auth.Scope{Owner: row.owner, Space: row.space}) {
		return row, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if row.digest != c.specDigest {
		return row, herrors.New(herrors.CodeStale, "err.stale")
	}
	return row, nil
}

var errUnknownTerminalSession = herrors.New(herrors.CodeInvalid, "err.unknown-session")

func updateTerminalSession(s *Server, ctx context.Context, row terminalSessionRow, raw json.RawMessage, close bool) error {
	var res wv1.SessionResp
	if err := json.Unmarshal(raw, &res); err != nil {
		return fmt.Errorf("decode terminal session operation: %w", err)
	}
	cursor := row.cursor
	if res.Cursor > cursor && !close {
		cursor = res.Cursor
	}
	open := row.open
	if close {
		open = false
	}
	_, err := s.db.ExecContext(ctx, "UPDATE terminal_sessions SET cursor=$2, open=$3 WHERE id=$1", row.id, cursor, open)
	if err != nil {
		return fmt.Errorf("update terminal session: %w", err)
	}
	return nil
}
