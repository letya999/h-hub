package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/letya999/h-hub/services/channel-hub/internal/config"
	"github.com/letya999/h-hub/services/channel-hub/internal/svc"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/lifecycle"
	"github.com/letya999/h-hub/shared/log"
	"github.com/letya999/h-hub/shared/peertls"
	"github.com/letya999/h-hub/shared/store"
)

func main() {
	l := log.New("channel-hub", os.Stderr)
	if err := run(context.Background(), l); err != nil {
		l.Error(context.Background(), "fatal", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, l *log.L) error {
	cfg, err := config.Env()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	db, err := store.Connect(ctx, cfg.DSN)
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	defer db.Close() //nolint:errcheck // best-effort close
	if err := fsm.EnsureSchema(ctx, db, "fsm"); err != nil {
		return fmt.Errorf("fsm schema: %w", err)
	}
	if err := store.Migrate(ctx, db, svc.Migrations(), "migrations"); err != nil {
		return fmt.Errorf("migrations: %w", err)
	}
	deps, err := loadDeps(cfg)
	if err != nil {
		return err
	}
	s := svc.New(cfg.Sub, db, deps)
	sctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	g := lifecycle.NewGroup(sctx)
	defer g.Stop()
	g.Go(func(ctx context.Context) { s.Loops(ctx, l) })
	srv := &http.Server{Addr: ":9000", Handler: s.Mux(), ReadHeaderTimeout: 5 * time.Second}
	if err := lifecycle.Serve(sctx, srv, 5*time.Second); err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}

func loadDeps(cfg config.C) (svc.Deps, error) {
	keys, err := httpapi.LoadServiceMaterial(cfg.Keys, cfg.Sub)
	if err != nil {
		return svc.Deps{}, fmt.Errorf("load channel service keys: %w", err)
	}
	peer, err := peertls.Load(cfg.Keys)
	if err != nil {
		return svc.Deps{}, fmt.Errorf("configure channel peer TLS: %w", err)
	}
	return svc.Deps{IdentityURL: cfg.IdentityURL, TaskURL: cfg.TaskURL,
		SpawnURL: cfg.SpawnURL, ModelURL: cfg.ModelURL, BrokerURL: cfg.BrokerURL, FormOrigin: cfg.FormOrigin,
		ToolURL: cfg.ToolURL, Issuer: keys.Issuer,
		OperatorPub: keys.Operator, SelfKey: keys.Key, Edges: keys.Edges, BrokerPeer: peer,
		TG: svc.NewTGAPI("https://api.telegram.org"), Now: time.Now}, nil
}
