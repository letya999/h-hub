package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

type transferMode string

const (
	compareMode   transferMode = ""
	cutoverMode   transferMode = "cutover"
	bootstrapMode transferMode = "bootstrap"
)

func readMode(args []string) (transferMode, bool) {
	if len(args) == 0 {
		return compareMode, true
	}
	mode := transferMode(args[0])
	return mode, len(args) == 1 && (mode == cutoverMode || mode == bootstrapMode)
}

func cutoverRecorded(ctx context.Context, target *sql.DB) (bool, error) {
	exists, err := relationExists(ctx, target, "public.skill_registry_cutover")
	if err != nil || !exists {
		return false, err
	}
	var recorded bool
	if err := target.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM public.skill_registry_cutover)").Scan(&recorded); err != nil {
		return false, fmt.Errorf("read skill registry cutover: %w", err)
	}
	return recorded, nil
}

func sourceRegistry(ctx context.Context, source *sql.DB, mode transferMode) (bool, error) {
	if mode == compareMode {
		return true, nil
	}
	present, expected, err := registryRelations(ctx, source)
	if err != nil {
		return false, err
	}
	version, err := sourceVersion(ctx, source)
	if err != nil {
		return false, err
	}
	if mode == bootstrapMode && (present != 0 || version != 0) {
		return false, errors.New("existing installation requires the offline skill cutover")
	}
	if present == expected {
		return true, nil
	}
	const firstRegistryMigration = 6
	if present != 0 || version >= firstRegistryMigration {
		return false, errors.New("incomplete source skill registry schema")
	}
	return false, requireNoSourcePublications(ctx, source)
}

func registryRelations(ctx context.Context, source *sql.DB) (present, expected int, err error) {
	for _, table := range registryTables {
		if table.name == outbox {
			continue
		}
		expected++
		exists, err := relationExists(ctx, source, table.name)
		if err != nil {
			return 0, 0, err
		}
		if exists {
			present++
		}
	}
	return present, expected, nil
}

func relationExists(ctx context.Context, db *sql.DB, table string) (bool, error) {
	var exists bool
	if err := db.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil {
		return false, fmt.Errorf("inspect relation %s: %w", table, err)
	}
	return exists, nil
}

func sourceVersion(ctx context.Context, source *sql.DB) (int, error) {
	exists, err := relationExists(ctx, source, "public.schema_migrations")
	if err != nil || !exists {
		return 0, err
	}
	var version int
	if err := source.QueryRowContext(ctx, "SELECT coalesce(max(num), 0) FROM public.schema_migrations").Scan(&version); err != nil {
		return 0, fmt.Errorf("read source schema version: %w", err)
	}
	return version, nil
}

func requireNoSourcePublications(ctx context.Context, source *sql.DB) error {
	exists, err := relationExists(ctx, source, outbox)
	if err != nil || !exists {
		return err
	}
	var pending bool
	if err := source.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM fsm.outbox WHERE kind='space' AND topic='project-skill' AND done_at IS NULL)`).Scan(&pending); err != nil {
		return fmt.Errorf("check source publications: %w", err)
	}
	if pending {
		return errors.New("source skill registry is absent but has pending publications")
	}
	return nil
}

func requireEmptyTarget(ctx context.Context, target *sql.Tx) error {
	actual, err := readRegistry(ctx, target, false, nil)
	if err != nil {
		return err
	}
	if len(actual.spaces) != 0 {
		return errors.New("unmarked target registry is populated without a source registry")
	}
	return nil
}
