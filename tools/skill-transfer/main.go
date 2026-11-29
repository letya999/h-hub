// Command skill-transfer copies the skill registry within one Postgres
// installation. Stop spawn-controller and tool-hub before running it.
// Run from the repository root with HHUB_ADMIN_DSN, as for hubctl init.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/signal"
	"syscall"

	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

const (
	spawnDB   = "spawn_controller"
	toolhubDB = "tool_hub"
)

func main() {
	mode, ok := readMode(os.Args[1:])
	if !ok {
		fmt.Fprintln(os.Stderr, "usage: skill-transfer [cutover|bootstrap] (with HHUB_ADMIN_DSN)")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dsn := os.Getenv("HHUB_ADMIN_DSN") //nolint:forbidigo // offline operator command shares the install DSN
	spaces, err := moveRegistry(ctx, dsn, mode)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	result := "skill registry cutover confirmed"
	if mode == compareMode {
		result = fmt.Sprintf("skill registry verified for %d spaces", spaces)
	}
	if _, err := fmt.Fprintln(os.Stdout, result); err != nil {
		fmt.Fprintln(os.Stderr, "write transfer result:", err)
		os.Exit(1)
	}
}

func moveRegistry(ctx context.Context, adminDSN string, mode transferMode) (int, error) {
	base, err := url.Parse(adminDSN)
	if err != nil || base.Host == "" || (base.Scheme != "postgres" && base.Scheme != "postgresql") {
		return 0, errors.New("skill transfer requires HHUB_ADMIN_DSN as a Postgres URL")
	}
	target, err := database(ctx, *base, toolhubDB, toolhubDB)
	if err != nil {
		return 0, err
	}
	defer target.Close() //nolint:errcheck // connection is already idle at return
	return moveFromSource(ctx, *base, registryDB{toolhubDB, target}, mode)
}

func moveFromSource(ctx context.Context, base url.URL, target registryDB, mode transferMode) (int, error) {
	recorded, err := cutoverRecorded(ctx, target.pool)
	if err != nil || (recorded && mode == bootstrapMode) {
		return 0, err
	}
	openSource := database
	if mode == cutoverMode {
		openSource = retirementConnection
	}
	source, err := openSource(ctx, base, spawnDB, spawnDB)
	if err != nil {
		return 0, err
	}
	defer source.Close() //nolint:errcheck // source migration and target commit have settled
	from := registryDB{spawnDB, source}
	schema := os.DirFS("services/spawn-controller/internal/svc")
	var spaces int
	if !recorded || mode == compareMode {
		spaces, err = transferStopped(ctx, from, target, mode, schema)
	}
	if err == nil && mode == cutoverMode {
		err = retireVerified(ctx, from, target, schema)
	}
	return spaces, err
}

func transferStopped(ctx context.Context, source, target registryDB, mode transferMode, schema fs.FS) (int, error) {
	if err := errors.Join(requireStopped(ctx, source.pool, source.name), requireStopped(ctx, target.pool, target.name)); err != nil {
		return 0, err
	}
	if err := prepareTarget(ctx, target.pool); err != nil {
		return 0, err
	}
	return transfer(ctx, source, target, mode, schema)
}

func database(ctx context.Context, base url.URL, name, role string) (*sql.DB, error) {
	base.Path, base.RawPath = "/"+name, ""
	query := base.Query()
	query.Del("database")
	query.Del("dbname")
	if role != "" {
		query.Set("role", role)
	}
	base.RawQuery = query.Encode()
	db, err := store.Connect(ctx, base.String())
	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", name, err)
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func prepareTarget(ctx context.Context, db *sql.DB) error {
	var ownerHasRole bool
	if err := db.QueryRowContext(ctx, "SELECT current_database()=$1 AND current_user=$1", toolhubDB).Scan(&ownerHasRole); err != nil {
		return fmt.Errorf("check tool-hub schema owner: %w", err)
	}
	if !ownerHasRole {
		return errors.New("skill transfer needs tool-hub's role to prepare its schema")
	}
	if err := fsm.EnsureSchema(ctx, db, "fsm"); err != nil {
		return fmt.Errorf("prepare tool-hub outbox: %w", err)
	}
	if err := store.Migrate(ctx, db, os.DirFS("services/tool-hub/internal/svc"), "migrations"); err != nil {
		return fmt.Errorf("prepare tool-hub registry: %w", err)
	}
	return nil
}
