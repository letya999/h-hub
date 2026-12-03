// memory-hub owns the private vault and the published memory index.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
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
	peers, err := loadPeers(cfg)
	if err != nil {
		return err
	}
	g := lifecycle.NewGroup(ctx)
	defer g.Stop()
	g.Go(func(loop context.Context) { s.Loops(loop, l) })
	mux := s.Mux(peers.service)
	mux.Handle("/v1/Tidy", svc.TidyHandler(s, svc.TidyPeer{Verify: peers.operator, Tokens: peers.tokens, SpawnURL: cfg.SpawnURL, ToolURL: cfg.ToolURL}))
	server := &http.Server{Addr: ":9000", Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	if err := lifecycle.Serve(ctx, server, 5*time.Second); err != nil {
		return fmt.Errorf("serve memory: %w", err)
	}
	return nil
}

type memoryPeers struct {
	service, operator httpapi.Verifier
	tokens            *idv1.ServiceTokens
}

func loadPeers(cfg config.C) (memoryPeers, error) {
	var out memoryPeers
	pub, issuerErr := auth.LoadPublicKey(filepath.Join(cfg.Keys, "pubs", "identity-hub.pub"))
	operator, operatorErr := auth.LoadPublicKey(filepath.Join(cfg.Keys, "pubs", "operator.pub"))
	key, keyErr := auth.LoadPrivateKey(filepath.Join(cfg.Keys, "service.key"))
	if err := errors.Join(issuerErr, operatorErr, keyErr); err != nil {
		return out, fmt.Errorf("memory service keys: %w", err)
	}
	raw, err := os.ReadFile(filepath.Join(cfg.Keys, "edges"))
	if err != nil {
		return out, fmt.Errorf("read memory edge table: %w", err)
	}
	tab, err := edges.Parse(string(raw))
	if err != nil {
		return out, fmt.Errorf("parse memory edge table: %w", err)
	}
	out.service = httpapi.ServiceVerifier(pub, cfg.Sub, tab.For(cfg.Sub), time.Now)
	out.operator = httpapi.EdgeVerifier(operator, "operator", cfg.Sub, tab.For(cfg.Sub), time.Now)
	out.tokens = idv1.NewServiceTokens(cfg.IdentityURL, cfg.Sub, key, time.Now)
	return out, nil
}
