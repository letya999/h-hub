package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Transaction runs a single read/write transaction and commits its result.
func Transaction[T any](ctx context.Context, db *sql.DB, work func(*sql.Tx) (T, error)) (T, error) {
	var zero T
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return zero, fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // commit or rollback closes the transaction
	out, err := work(tx)
	if err != nil {
		return zero, err
	}
	if err := tx.Commit(); err != nil {
		return zero, fmt.Errorf("commit transaction: %w", err)
	}
	return out, nil
}

// ExecTransaction runs a single transaction with no result value.
func ExecTransaction(ctx context.Context, db *sql.DB, work func(*sql.Tx) error) error {
	_, err := Transaction(ctx, db, func(tx *sql.Tx) (struct{}, error) { return struct{}{}, work(tx) })
	return err
}
