package fsm

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"strings"
)

//go:embed schema.sql
var schemaSQL string

// EnsureSchema creates the fsm schema and its uniform tables under the
// given name ("fsm" in production, a test schema in tests). It is
// idempotent and safe to run at every service boot; an advisory lock
// serializes concurrent callers because CREATE SCHEMA IF NOT EXISTS
// races under parallel first boots.
func EnsureSchema(ctx context.Context, db *sql.DB, schema string) error {
	if err := checkSchema(schema); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin fsm schema: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(735715)"); err != nil {
		return fmt.Errorf("fsm schema lock: %w", err)
	}
	ddl := strings.ReplaceAll(schemaSQL, "{{schema}}", schema)
	if _, err := tx.ExecContext(ctx, ddl); err != nil {
		return fmt.Errorf("fsm schema: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit fsm schema: %w", err)
	}
	return nil
}
