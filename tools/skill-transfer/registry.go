package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
)

const (
	outbox        = "fsm.outbox"
	outboxColumns = "kind,machine_id,topic,payload,due_at,done_at,created_at"
)

type registryTable struct {
	name, space, order, values string
}

func (t registryTable) selectRows(source bool) string {
	if t.name != outbox {
		// File verification belongs to tool-hub and is outside the earlier writer transfer.
		return "SELECT " + t.space + ", (to_jsonb(r)-'file_digest')::text FROM " + t.name + " r ORDER BY " + t.order
	}
	sql := "SELECT machine_id, (to_jsonb(r)-'seq')::text FROM fsm.outbox r" +
		" WHERE kind='space' AND topic='project-skill'"
	if source {
		sql += " AND done_at IS NULL"
	}
	return sql + " ORDER BY seq"
}

func (t registryTable) insertRow() string {
	columns := ""
	if t.name == outbox {
		columns = "(" + outboxColumns + ")"
	}
	// JSONB columns bypass populate_record, which turns JSON null into SQL NULL.
	return "INSERT INTO " + t.name + columns + " SELECT " + t.values +
		" FROM jsonb_populate_record(NULL::" + t.name + ", $1::jsonb)"
}

type snapshot struct {
	spaces map[string][32]byte
	queue  [32]byte
}

func readRegistry(ctx context.Context, tx *sql.Tx, source bool, copyTo *sql.Tx) (snapshot, error) {
	result := snapshot{spaces: map[string][32]byte{}}
	for _, t := range registryTables {
		rows, err := tx.QueryContext(ctx, t.selectRows(source))
		if err != nil {
			return result, fmt.Errorf("read %s: %w", t.name, err)
		}
		if err := result.consume(ctx, rows, t, copyTo); err != nil {
			return result, fmt.Errorf("read or copy %s: %w", t.name, err)
		}
	}
	return result, nil
}

func (s *snapshot) consume(ctx context.Context, rows *sql.Rows, t registryTable, copyTo *sql.Tx) error {
	defer rows.Close() //nolint:errcheck // Rows.Err checks the result
	insert := t.insertRow()
	for rows.Next() {
		var space, body string
		if err := rows.Scan(&space, &body); err != nil {
			return fmt.Errorf("decode registry row: %w", err)
		}
		s.spaces[space] = addRow(s.spaces[space], t.name, body)
		if t.name == outbox {
			s.queue = addRow(s.queue, t.name, body)
		}
		if copyTo != nil {
			if _, err := copyTo.ExecContext(ctx, insert, body); err != nil {
				return fmt.Errorf("copy registry row: %w", err)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read registry rows: %w", err)
	}
	return nil
}

func addRow(sum [32]byte, table, row string) [32]byte {
	body := append(sum[:], table...)
	body = append(body, 0)
	return sha256.Sum256(append(body, row...))
}
