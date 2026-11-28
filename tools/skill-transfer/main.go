// Command skill-transfer copies the skill registry within one Postgres
// installation. Stop spawn-controller and tool-hub before running it.
// Run from the repository root with HHUB_ADMIN_DSN, as for hubctl init.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: skill-transfer (with HHUB_ADMIN_DSN and both writers stopped)")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dsn := os.Getenv("HHUB_ADMIN_DSN") //nolint:forbidigo // offline operator command shares the install DSN
	spaces, err := moveRegistry(ctx, dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if _, err := fmt.Fprintf(os.Stdout, "skill registry verified for %d spaces\n", spaces); err != nil {
		fmt.Fprintln(os.Stderr, "write transfer result:", err)
		os.Exit(1)
	}
}

func moveRegistry(ctx context.Context, adminDSN string) (int, error) {
	base, err := url.Parse(adminDSN)
	if err != nil || base.Host == "" || (base.Scheme != "postgres" && base.Scheme != "postgresql") {
		return 0, errors.New("skill transfer requires HHUB_ADMIN_DSN as a Postgres URL")
	}
	source, err := database(ctx, *base, spawnDB, "")
	if err != nil {
		return 0, err
	}
	defer source.Close() //nolint:errcheck // connection is already idle at return
	target, err := database(ctx, *base, toolhubDB, toolhubDB)
	if err != nil {
		return 0, err
	}
	defer target.Close() //nolint:errcheck // connection is already idle at return
	if err := requireStopped(ctx, source, spawnDB); err != nil {
		return 0, err
	}
	if err := requireStopped(ctx, target, toolhubDB); err != nil {
		return 0, err
	}
	if err := prepareTarget(ctx, target); err != nil {
		return 0, err
	}
	return transfer(ctx, registryDB{spawnDB, source}, registryDB{toolhubDB, target})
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
