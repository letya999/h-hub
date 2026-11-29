package main

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"

	"github.com/letya999/h-hub/shared/store"
)

const lastSourceRegistryMigration = 7

// Materialize passport-only skills using their original migration before copying or marking the target.
func materializeSource(ctx context.Context, source *sql.DB, schema fs.FS) error {
	version, err := sourceVersion(ctx, source)
	if err != nil || version == 0 || version >= lastSourceRegistryMigration {
		return err
	}
	if err := store.MigrateThrough(ctx, source, schema, "migrations", lastSourceRegistryMigration); err != nil {
		return fmt.Errorf("materialize previous passport skill seeds: %w", err)
	}
	return nil
}
