package fsm

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// OutEffect is one pending outbox row as the executor reads it.
type OutEffect struct {
	Seq       int64
	Kind      string
	MachineID string
	Topic     string
	Payload   []byte
	Attempts  int
}

// DueEffects lists pending outbox rows of a schema in commit order.
// Rows stay pending until the executor records an outcome or retry.
func DueEffects(ctx context.Context, db *sql.DB, schema string,
	now time.Time, limit int) ([]OutEffect, error) {
	if err := checkSchema(schema); err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT seq, kind, machine_id, topic, payload, attempts
		FROM `+schema+`.outbox
		WHERE done_at IS NULL AND due_at <= $1 ORDER BY seq LIMIT $2`, now, limit)
	return readEffects(rows, err)
}

func dueEffectsByKind(ctx context.Context, db *sql.DB, now time.Time, pass OutboxPass) ([]OutEffect, error) {
	rows, err := db.QueryContext(ctx, `SELECT seq, kind, machine_id, topic, payload, attempts
		FROM fsm.outbox
		WHERE done_at IS NULL AND due_at <= $1 AND (kind=$2)=$4 AND ($5='' OR topic<>$5) ORDER BY seq LIMIT $3`,
		now, pass.Kind, pass.Limit, !pass.OtherKind, pass.SkipTopic)
	return readEffects(rows, err)
}

func readEffects(rows *sql.Rows, err error) ([]OutEffect, error) {
	if err != nil {
		return nil, fmt.Errorf("due effects: %w", err)
	}
	defer rows.Close() //nolint:errcheck // best-effort close
	var out []OutEffect
	for rows.Next() {
		var e OutEffect
		if err := rows.Scan(&e.Seq, &e.Kind, &e.MachineID, &e.Topic, &e.Payload, &e.Attempts); err != nil {
			return nil, fmt.Errorf("scan effect: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("due effects: %w", err)
	}
	return out, nil
}

type effectSettlement struct {
	due    time.Time
	done   bool
	failed bool
	code   string
}

func recordEffect(ctx context.Context, db *sql.DB, row OutEffect, result effectSettlement) error {
	_, err := db.ExecContext(ctx, `UPDATE fsm.outbox SET due_at=$2,
		done_at=CASE WHEN $3 THEN now() ELSE NULL END,
		attempts=attempts+CASE WHEN $4 THEN 1 ELSE 0 END, failure_code=$5
		WHERE seq=$1 AND done_at IS NULL AND attempts=$6`,
		row.Seq, result.due, result.done, result.failed, result.code, row.Attempts)
	if err != nil {
		return fmt.Errorf("record effect: %w", err)
	}
	return nil
}
