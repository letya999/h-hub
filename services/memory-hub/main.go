// memory-hub owns the private vault and the published memory index.
package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/letya999/h-hub/services/memory-hub/internal/config"
	"github.com/letya999/h-hub/services/memory-hub/internal/svc"
	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/clock"
	"github.com/letya999/h-hub/shared/edges"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/lifecycle"
	"github.com/letya999/h-hub/shared/log"
	"github.com/letya999/h-hub/shared/store"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	l := log.New("memory-hub", os.Stderr)
	if err := run(ctx, l); err != nil {
		l.Error(ctx, "fatal", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, l *log.L) error {
	cfg, err := config.Env()
	if err != nil {
		return fmt.Errorf("memory config: %w", err)
	}
	vault, err := os.OpenRoot(cfg.Vault)
	if err != nil {
		return fmt.Errorf("open private memory vault: %w", err)
	}
	defer vault.Close() //nolint:errcheck // directory handle
	db, err := store.Connect(ctx, cfg.DSN)
	if err != nil {
		return fmt.Errorf("memory store: %w", err)
	}
	defer db.Close() //nolint:errcheck // database handle
	s, err := svc.Open(ctx, db, vault, clock.System(), cfg.ModelURL)
	if err != nil {
		return fmt.Errorf("initialize memory service: %w", err)
	}
	if err := s.Rebuild(ctx); err != nil {
		return fmt.Errorf("verify and rebuild memory index: %w", err)
	}
	verify, err := verifier(cfg)
	if err != nil {
		return err
	}
	g := lifecycle.NewGroup(ctx)
	defer g.Stop()
	g.Go(func(loop context.Context) { s.Loops(loop, l) })
	server := &http.Server{Addr: ":9000", Handler: s.Mux(verify), ReadHeaderTimeout: 5 * time.Second}
	if err := lifecycle.Serve(ctx, server, 5*time.Second); err != nil {
		return fmt.Errorf("serve memory: %w", err)
	}
	return nil
}

func verifier(cfg config.C) (httpapi.Verifier, error) {
	pub, err := auth.LoadPublicKey(filepath.Join(cfg.Keys, "pubs", "identity-hub.pub"))
	if err != nil {
		return nil, fmt.Errorf("memory issuer: %w", err)
	}
	raw, err := os.ReadFile(filepath.Join(cfg.Keys, "edges"))
	if err != nil {
		return nil, fmt.Errorf("read memory edge table: %w", err)
	}
	tab, err := edges.Parse(string(raw))
	if err != nil {
		return nil, fmt.Errorf("parse memory edge table: %w", err)
	}
	return httpapi.ServiceVerifier(pub, cfg.Sub, tab.For(cfg.Sub), time.Now), nil
}
