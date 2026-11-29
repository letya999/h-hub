package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

// Earlier cutovers could mark an empty target before the passport backfill ran.
// Keep any source seed that the target has neither imported nor explicitly purged.
func checkSourceSeeds(ctx context.Context, version int, source, target *sql.DB) error {
	if version < firstRegistryMigration {
		return requireNoUntransferredSeeds(ctx, source)
	}
	rows, err := source.QueryContext(ctx, `SELECT space,sources FROM skill_imports
		WHERE jsonb_typeof(sources)='object' AND sources<>'{}'::jsonb`)
	if err != nil {
		return fmt.Errorf("inspect retained skill seeds: %w", err)
	}
	defer rows.Close() //nolint:errcheck // Rows.Err checks iteration
	for rows.Next() {
		var space string
		var seeds []byte
		if err := rows.Scan(&space, &seeds); err != nil {
			return fmt.Errorf("read retained skill seeds: %w", err)
		}
		if err := proveImportedSeeds(ctx, target, space, seeds); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read source skill imports: %w", err)
	}
	return nil
}

func proveImportedSeeds(ctx context.Context, target *sql.DB, space string, seeds []byte) error {
	var status string
	err := target.QueryRowContext(ctx, `SELECT coalesce((SELECT CASE WHEN sources=$2::jsonb OR sources='false'::jsonb
		THEN 'accounted' WHEN sources='null'::jsonb THEN 'imported' ELSE 'different' END
		FROM skill_imports WHERE space=$1),'absent')`, space, seeds).Scan(&status)
	if err != nil {
		return fmt.Errorf("inspect imported skill seeds: %w", err)
	}
	switch status {
	case "accounted":
		return nil
	case "imported":
		return proveConsumedSeeds(ctx, target, space, seeds)
	default:
		return fmt.Errorf("unaccounted passport skill seeds in space %s: preserve both databases for recovery", space)
	}
}

func proveConsumedSeeds(ctx context.Context, target *sql.DB, space string, seeds []byte) error {
	trees, err := thv1.DecodeSkillSeeds(seeds)
	if err != nil {
		return fmt.Errorf("decode historical skills in %s: %w", space, err)
	}
	for name, tree := range trees {
		raw, err := json.Marshal(tree)
		if err != nil {
			return fmt.Errorf("encode historical skill tree: %w", err)
		}
		var found bool
		err = target.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM skill_revisions
			WHERE space=$1 AND name=$2 AND origin='platform' AND content=$3::jsonb)`, space, name, raw).Scan(&found)
		if err != nil {
			return fmt.Errorf("verify historical skill tree: %w", err)
		}
		if !found {
			return fmt.Errorf("unaccounted passport skill %s in space %s: preserve both databases for recovery", name, space)
		}
	}
	return nil
}
