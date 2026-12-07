package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/letya999/h-hub/services/credential-broker/internal/keyring"
	"github.com/letya999/h-hub/shared/store"
)

const deleteKeyringDraft = "delete-keyring-draft"

const managedDraftSource = `SELECT a.source FROM connector_versions v JOIN connector_accounts a ON a.id=v.account
	WHERE v.id=?1 AND v.source_item=v.id AND v.source_mode='managed' AND a.source<>'sqlcipher'`

func queueManagedDraftDeletion(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO fsm_outbox (kind,machine_id,topic)
		SELECT 'credential-version',?1,?2 WHERE EXISTS (`+managedDraftSource+`)`, id, deleteKeyringDraft)
	if err != nil {
		return fmt.Errorf("queue managed draft deletion: %w", err)
	}
	return nil
}

type draftDeletion struct {
	seq int64
	id  string
}

func sweepKeyringDrafts(ctx context.Context, s *Server) error {
	now := s.deps.Now()
	rows, err := s.db.QueryContext(ctx, `SELECT seq,machine_id FROM fsm_outbox WHERE kind='credential-version'
		AND topic=?1 AND done_at IS NULL AND due_at<=?2 ORDER BY seq LIMIT 16`, deleteKeyringDraft, now.Unix())
	if err != nil {
		return fmt.Errorf("read keyring cleanup: %w", err)
	}
	deletions, err := store.CollectRows(rows, []draftDeletion{}, func(row store.RowScanner) (draftDeletion, error) {
		var d draftDeletion
		if err := row.Scan(&d.seq, &d.id); err != nil {
			return d, fmt.Errorf("read draft locator: %w", err)
		}
		return d, nil
	})
	if err != nil {
		return fmt.Errorf("collect keyring cleanup: %w", err)
	}
	var result error
	for _, d := range deletions {
		result = errors.Join(result, completeDraftDeletion(ctx, s, d, now))
	}
	return result
}

func completeDraftDeletion(ctx context.Context, s *Server, d draftDeletion, now time.Time) error {
	err := removeManagedDraft(ctx, s, d.id)
	if err != nil {
		_, retryErr := s.db.ExecContext(ctx, "UPDATE fsm_outbox SET due_at=?2 WHERE seq=?1", d.seq, now.Add(30*time.Second).Unix())
		return fmt.Errorf("retry keyring cleanup: %w", errors.Join(err, retryErr))
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE fsm_outbox SET done_at=?2 WHERE seq=?1", d.seq, now.Unix()); err != nil {
		return fmt.Errorf("finish keyring cleanup: %w", err)
	}
	return nil
}

func removeManagedDraft(ctx context.Context, s *Server, id string) error {
	var source string
	err := s.db.QueryRowContext(ctx, managedDraftSource+` AND EXISTS (SELECT 1 FROM fsm_machines m
		WHERE m.kind='credential-version' AND m.id=v.id AND m.state='discarded')`, id).Scan(&source)
	if err != nil {
		return fmt.Errorf("read discarded keyring draft: %w", err)
	}
	backend, err := s.deps.Sources.backend(source)
	if err != nil {
		return err
	}
	managed, ok := backend.(managedConnectorSource)
	if !ok {
		return unavailableSource(keyring.ErrUnavailable)
	}
	s.deps.Sources.keyringWrites.Lock()
	defer s.deps.Sources.keyringWrites.Unlock()
	if err := managed.DeleteManaged(ctx, id); err != nil {
		return unavailableSource(err)
	}
	return nil
}
