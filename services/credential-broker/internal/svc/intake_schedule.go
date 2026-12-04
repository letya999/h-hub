package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

func (s *Server) runIntakeDeadlines(ctx context.Context) (time.Time, error) {
	now := s.deps.Now()
	ops := connectorOAuthOps{connectorFormOps{s}}
	_, refreshErr := oauthMachine.Sweep(ctx, s.db, now, 16, ops.closeOAuthForm)
	_, formErr := connectorFormMachine.Sweep(ctx, s.db, now, 16, clearConnectorIntake)
	_, err := s.db.ExecContext(ctx, `UPDATE connector_forms SET browser_receipt=NULL, oauth_return_hash=NULL, oauth_return_proof=NULL
		WHERE expires_at<=?1 AND (browser_receipt IS NOT NULL OR oauth_return_hash IS NOT NULL)`, now.Unix())
	if err != nil {
		err = fmt.Errorf("erase expired credential receipt: %w", err)
	}
	if err := errors.Join(refreshErr, formErr, expireCredentialCandidates(ctx, s, now),
		s.sweepConnectorOutcomes(ctx), sweepKeyringDrafts(ctx, s), err); err != nil {
		return time.Time{}, err
	}
	return sqliteWorkTime(ctx, s.db, `SELECT min(wake_at) FROM (
		SELECT deadline_at AS wake_at FROM fsm_machines WHERE kind IN
			('connector-oauth','connector-form','credential-version','credential-binding','connector-issue')
		UNION ALL SELECT due_at FROM fsm_outbox WHERE kind='credential-version' AND topic='delete-keyring-draft' AND done_at IS NULL
		UNION ALL SELECT expires_at FROM connector_forms WHERE browser_receipt IS NOT NULL OR oauth_return_hash IS NOT NULL
	)`)
}

func sqliteWorkTime(ctx context.Context, db *sql.DB, query string, args ...any) (time.Time, error) {
	var stamp sql.NullInt64
	if err := db.QueryRowContext(ctx, query, args...).Scan(&stamp); err != nil {
		return time.Time{}, fmt.Errorf("read credential work schedule: %w", err)
	}
	if !stamp.Valid {
		return time.Time{}, nil
	}
	return time.Unix(stamp.Int64, 0), nil
}
