package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"

	"github.com/letya999/h-hub/shared/store"
)

const retiredRegistryVersion = 8

// The offline migration authorization expires when the source connection closes.
func retirementConnection(ctx context.Context, base url.URL, name, role string) (*sql.DB, error) {
	query := base.Query()
	query.Set("hhub.skill_registry_cutover", "verified")
	base.RawQuery = query.Encode()
	return database(ctx, base, name, role)
}

func retireVerified(ctx context.Context, source, target registryDB, schema fs.FS) error {
	done, err := cutoverRecorded(ctx, target.pool)
	if err != nil {
		return err
	}
	if !done {
		return errors.New("source registry retirement requires verified tool-hub cutover")
	}
	version, err := sourceVersion(ctx, source.pool)
	if err != nil || version == 0 || version >= retiredRegistryVersion {
		return err
	}
	if err := errors.Join(requireStopped(ctx, source.pool, source.name), requireStopped(ctx, target.pool, target.name)); err != nil {
		return err
	}
	if err := checkSourceSeeds(ctx, version, source.pool, target.pool); err != nil {
		return err
	}
	if err := store.MigrateThrough(ctx, source.pool, schema, "migrations", retiredRegistryVersion); err != nil {
		return fmt.Errorf("retire transferred skill registry: %w", err)
	}
	return nil
}

// An already marked destination can have newer writes. Preserve older passport
// seeds if a pre-registry backup was paired with that destination.
func requireNoUntransferredSeeds(ctx context.Context, db *sql.DB) error {
	var seeds bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM spaces WHERE
		coalesce(spec #> '{workspace,skills}', '{}'::jsonb) NOT IN ('{}'::jsonb,'null'::jsonb))`).Scan(&seeds)
	if err != nil {
		return fmt.Errorf("inspect pre-registry passport seeds: %w", err)
	}
	if seeds {
		return errors.New("marked target paired with pre-registry skill seeds: preserve both databases and reconcile the backup pair")
	}
	return nil
}
