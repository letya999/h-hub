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
	"syscall"
	"time"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/config"
	"github.com/letya999/h-hub/services/tool-hub/internal/svc"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/lifecycle"
	"github.com/letya999/h-hub/shared/log"
	"github.com/letya999/h-hub/shared/peertls"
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
	peer, err := peertls.Load(cfg.Keys)
	if err != nil {
		return fmt.Errorf("configure tool peer TLS: %w", err)
	}
	s, err := openServer(ctx, cfg, db, l, peer)
	if err != nil {
		return err
	}
	sctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	g := lifecycle.NewGroup(sctx)
	defer g.Stop()
	g.Go(func(ctx context.Context) { s.Loops(ctx, l) })
	return serve(sctx, s.Mux(), peer)
}

func openServer(ctx context.Context, cfg config.C, db *sql.DB, l *log.L, peer *peertls.Identity) (*svc.Server, error) {
	if err := svc.SeedOperatorRecipes(ctx, db); err != nil {
		return nil, fmt.Errorf("seed operator recipes: %w", err)
	}
	keys, err := httpapi.LoadServiceMaterial(cfg.Keys, cfg.Sub)
	if err != nil {
		return nil, fmt.Errorf("tool service identity: %w", err)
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
		Issuer:              keys.Issuer,
		OperatorPub:         keys.Operator,
		SelfKey:             keys.Key,
		Edges:               keys.Edges,
		Now:                 time.Now,
		Peer:                peer,
	}, l), nil
}

func serve(ctx context.Context, h http.Handler, peer *peertls.Identity) error {
	srv := &http.Server{Addr: listenAddr, Handler: h, ReadHeaderTimeout: 5 * time.Second}
	if err := peer.Serve(ctx, srv, []string{thv1.FormProgressOp}); err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}
