package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"strings"
)

var registryTables = []registryTable{
	{"public.skill_revisions", "space", "space,name,origin,revision",
		"space,name,origin,revision,$1::jsonb->'metadata',$1::jsonb->'content',search"},
	{"public.skill_selections", "space", "space,name,origin", "*"},
	{"public.skill_imports", "space", "space", "space,$1::jsonb->'sources'"},
	{"public.skill_sources", "space", "space", "*"},
	{"public.skill_choices", "space", "space,name", "*"},
	{"public.skill_change_receipts", "space", "space,key", "space,key,digest,$1::jsonb->'response'"},
	{outbox, "machine_id", "seq", outboxColumns},
}

type registryDB struct {
	name string
	pool *sql.DB
}

func transfer(ctx context.Context, source, target registryDB, mode transferMode, schema fs.FS) (int, error) {
	if source.name == target.name {
		return 0, errors.New("skill transfer requires separate source and target databases")
	}
	if mode == cutoverMode {
		if err := materializeSource(ctx, source.pool, schema); err != nil {
			return 0, err
		}
	}
	hasRegistry, err := sourceRegistry(ctx, source.pool, mode)
	if err != nil {
		return 0, err
	}
	from, err := lockRegistry(ctx, source, hasRegistry)
	if err != nil {
		return 0, err
	}
	defer from.Rollback() //nolint:errcheck // source is never committed
	to, err := lockRegistry(ctx, target, true)
	if err != nil {
		return 0, err
	}
	defer to.Rollback() //nolint:errcheck // transaction is closed by commit

	spaces, err := transferRows(ctx, from, to, hasRegistry, mode)
	if err != nil {
		return 0, err
	}
	if err := errors.Join(requireStopped(ctx, from, source.name), requireStopped(ctx, to, target.name)); err != nil {
		return 0, err
	}
	if err := to.Commit(); err != nil {
		return 0, fmt.Errorf("commit skill transfer: %w", err)
	}
	return spaces, nil
}

func transferRows(ctx context.Context, from, to *sql.Tx, hasRegistry bool, mode transferMode) (int, error) {
	var spaces int
	var err error
	if hasRegistry {
		spaces, err = compareAndCopy(ctx, from, to)
	} else {
		err = requireEmptyTarget(ctx, to)
	}
	if err != nil || mode == compareMode {
		return spaces, err
	}
	if _, err := to.ExecContext(ctx, "INSERT INTO skill_registry_cutover VALUES (true)"); err != nil {
		return 0, fmt.Errorf("record skill registry cutover: %w", err)
	}
	return spaces, nil
}

func compareAndCopy(ctx context.Context, from, to *sql.Tx) (int, error) {
	actual, err := readRegistry(ctx, to, false, nil)
	if err != nil {
		return 0, err
	}
	var destination *sql.Tx
	if len(actual.spaces) == 0 {
		destination = to
	}
	expected, err := readRegistry(ctx, from, true, destination)
	if err != nil {
		return 0, err
	}
	if destination != nil {
		actual, err = readRegistry(ctx, to, false, nil)
		if err != nil {
			return 0, err
		}
	}
	if !maps.Equal(expected.spaces, actual.spaces) || expected.queue != actual.queue {
		return 0, errors.New("skill registry diverged; preserve both databases for recovery")
	}
	return len(expected.spaces), nil
}

type queryRow interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func requireStopped(ctx context.Context, db queryRow, name string) error {
	// PostgreSQL exposes the session user even when its backend type is hidden.
	var stopped bool
	err := db.QueryRowContext(ctx, `SELECT current_database()=$1 AND NOT EXISTS (
		SELECT 1 FROM pg_stat_activity WHERE datname=$1 AND pid<>pg_backend_pid()
			AND (backend_type='client backend' OR (backend_type IS NULL AND usesysid IS NOT NULL)))`, name).Scan(&stopped)
	if err != nil {
		return fmt.Errorf("check %s writers: %w", name, err)
	}
	if !stopped {
		return fmt.Errorf("must connect to %s with all other clients stopped", name)
	}
	return nil
}

func lockRegistry(ctx context.Context, db registryDB, hasRegistry bool) (*sql.Tx, error) {
	if err := requireStopped(ctx, db.pool, db.name); err != nil {
		return nil, err
	}
	tx, err := db.pool.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin %s snapshot: %w", db.name, err)
	}
	if !hasRegistry {
		return tx, nil
	}
	var tables []string
	for _, t := range registryTables {
		tables = append(tables, t.name)
	}
	if _, err := tx.ExecContext(ctx, "LOCK TABLE "+strings.Join(tables, ",")+
		" IN SHARE ROW EXCLUSIVE MODE NOWAIT"); err != nil {
		return nil, errors.Join(fmt.Errorf("lock %s registry while writers are stopped: %w", db.name, err), tx.Rollback())
	}
	if _, err := tx.ExecContext(ctx, "SET LOCAL TIME ZONE 'UTC'; SET LOCAL bytea_output='hex'"); err != nil {
		return nil, errors.Join(fmt.Errorf("establish snapshot format: %w", err), tx.Rollback())
	}
	return tx, nil
}
