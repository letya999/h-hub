// tool-hub: the admission point for tool calls — admits, projects and
// invokes tools under the caller's effective spec (blueprint 2.5).
package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/config"
	"github.com/letya999/h-hub/services/tool-hub/internal/svc"
	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/edges"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/lifecycle"
	"github.com/letya999/h-hub/shared/log"
	"github.com/letya999/h-hub/shared/store"
)

const listenAddr = ":9000"

func main() {
	l := log.New("tool-hub", os.Stderr)
	if err := runMode(context.Background(), l, os.Args[1:]); err != nil {
		l.Error(context.Background(), "fatal", err)
		os.Exit(1)
	}
}

func runMode(ctx context.Context, l *log.L, args []string) error {
	if len(args) == 0 {
		return run(ctx, l)
	}
	if len(args) == 4 && args[0] == "skill-files" && (args[1] == "migrate" || args[1] == "verify") {
		return runSkillFiles(ctx, args[2], args[3], args[1] == "verify")
	}
	return fmt.Errorf("expected skill-files migrate|verify DSN VOLUME")
}

func runSkillFiles(ctx context.Context, dsn, volume string, verify bool) error {
	db, err := store.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("open offline skill catalogue: %w", err)
	}
	defer db.Close() //nolint:errcheck // database handle
	count, err := prepareSkillFiles(ctx, db, volume, verify)
	if err != nil {
		return err
	}
	if _, err := fmt.Printf("verified %d skill revisions\n", count); err != nil {
		return fmt.Errorf("write skill verification result: %w", err)
	}
	return nil
}

func prepareSkillFiles(ctx context.Context, db *sql.DB, volume string, verify bool) (int, error) {
	if err := store.Migrate(ctx, db, svc.Migrations(), "migrations"); err != nil {
		return 0, fmt.Errorf("migrations: %w", err)
	}
	count, err := svc.TransferSkillRevisions(ctx, db, volume, verify)
	if err != nil {
		return 0, fmt.Errorf("verify skill revision files: %w", err)
	}
	return count, nil
}

func run(ctx context.Context, l *log.L) error {
	cfg, err := config.Env()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if err := wv1.PrepareSlots(cfg.Workers.MaxTotal); err != nil {
		return fmt.Errorf("initialize worker socket volume: %w", err)
	}
	db, err := store.Connect(ctx, cfg.DSN)
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	defer db.Close() //nolint:errcheck // best-effort close
	if err := fsm.EnsureSchema(ctx, db, "fsm"); err != nil {
		return fmt.Errorf("fsm schema: %w", err)
	}
	if _, err := prepareSkillFiles(ctx, db, cfg.SkillProjectionsDir, false); err != nil {
		return err
	}
	if err := svc.RestoreSkillViews(ctx, db, cfg.SkillProjectionsDir); err != nil {
		return fmt.Errorf("restore registry views: %w", err)
	}
	s, err := openServer(ctx, cfg, db, l)
	if err != nil {
		return err
	}
	sctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	g := lifecycle.NewGroup(sctx)
	defer g.Stop()
	g.Go(func(ctx context.Context) { s.Loops(ctx, l) })
	return serve(sctx, l, s.Mux())
}

func openServer(ctx context.Context, cfg config.C, db *sql.DB, l *log.L) (*svc.Server, error) {
	if err := svc.SeedOperatorRecipes(ctx, db); err != nil {
		return nil, fmt.Errorf("seed operator recipes: %w", err)
	}
	key, err := auth.LoadPrivateKey(filepath.Join(cfg.Keys, "service.key"))
	if err != nil {
		return nil, fmt.Errorf("service key: %w", err)
	}
	issuer, err := auth.LoadPublicKey(filepath.Join(cfg.Keys, "pubs", "identity-hub.pub"))
	if err != nil {
		return nil, fmt.Errorf("issuer key: %w", err)
	}
	operator, err := auth.LoadPublicKey(filepath.Join(cfg.Keys, "pubs", "operator.pub"))
	if err != nil {
		return nil, fmt.Errorf("operator key: %w", err)
	}
	edgeData, err := os.ReadFile(filepath.Join(cfg.Keys, "edges"))
	if err != nil {
		return nil, fmt.Errorf("edges: %w", err)
	}
	tab, err := edges.Parse(string(edgeData))
	if err != nil {
		return nil, fmt.Errorf("edge table: %w", err)
	}
	return svc.New(cfg.Sub, db, svc.Deps{
		WorkerProfiles:      cfg.Workers.Profiles,
		IdentityURL:         cfg.IdentityURL,
		SpawnURL:            cfg.SpawnURL,
		ChannelURL:          cfg.ChannelURL,
		TaskURL:             cfg.TaskURL,
		MemoryURL:           cfg.MemoryURL,
		ModelURL:            cfg.ModelURL,
		EgressURL:           cfg.EgressURL,
		ReviewedAccess:      cfg.ReviewedAccess,
		BrokerURL:           cfg.BrokerURL,
		WorkspaceDir:        cfg.WorkspaceDir,
		SkillProjectionsDir: cfg.SkillProjectionsDir,
		Issuer:              issuer,
		OperatorPub:         operator,
		SelfKey:             key,
		Edges:               tab.For(cfg.Sub),
		Now:                 time.Now,
	}, l), nil
}

func serve(ctx context.Context, l *log.L, h http.Handler) error {
	srv := &http.Server{Addr: listenAddr, Handler: h, ReadHeaderTimeout: 5 * time.Second}
	l.Info(ctx, "listening", "addr", listenAddr)
	if err := lifecycle.Serve(ctx, srv, 5*time.Second); err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}
