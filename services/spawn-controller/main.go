// spawn-controller: spaces, effective specs and the runtime
// lifecycle. The only service that touches the Docker Engine API.
package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/spawn-controller/internal/backend"
	"github.com/letya999/h-hub/services/spawn-controller/internal/config"
	"github.com/letya999/h-hub/services/spawn-controller/internal/svc"
	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/edges"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/lifecycle"
	"github.com/letya999/h-hub/shared/log"
	"github.com/letya999/h-hub/shared/store"
)

const listenAddr = ":9000"

func main() {
	l := log.New("spawn-controller", os.Stderr)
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
	if err := store.Migrate(ctx, db, svc.Migrations(), "migrations"); err != nil {
		return fmt.Errorf("migrations: %w", err)
	}
	s, err := openServer(ctx, cfg, db, l)
	if err != nil {
		return err
	}
	sctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go s.Loops(sctx, l)
	return serve(sctx, l, s.Mux())
}

func openServer(ctx context.Context, cfg config.C, db *sql.DB, l *log.L) (*svc.Server, error) {
	issuer, err := auth.LoadPublicKey(filepath.Join(cfg.Keys, "pubs", "identity-hub.pub"))
	if err != nil {
		return nil, fmt.Errorf("issuer key: %w", err)
	}
	toolKey, err := auth.LoadPublicKey(filepath.Join(cfg.Keys, "pubs", "tool-hub.pub"))
	if err != nil {
		return nil, fmt.Errorf("tool-hub key: %w", err)
	}
	brokerKey, err := auth.LoadPublicKey(filepath.Join(cfg.Keys, "pubs", "credential-broker.pub"))
	if err != nil {
		return nil, fmt.Errorf("broker key: %w", err)
	}
	key, err := auth.LoadPrivateKey(filepath.Join(cfg.Keys, "service.key"))
	if err != nil {
		return nil, fmt.Errorf("service key: %w", err)
	}
	edgeData, err := os.ReadFile(filepath.Join(cfg.Keys, "edges"))
	if err != nil {
		return nil, fmt.Errorf("edges: %w", err)
	}
	tab, err := edges.Parse(string(edgeData))
	if err != nil {
		return nil, fmt.Errorf("edges: %w", err)
	}
	docker := backend.New(cfg.DockerSock, cfg.NetworkName)
	workers, err := docker.ActivateWorkerProfiles(ctx, cfg.Workers)
	if err != nil {
		return nil, fmt.Errorf("worker startup: %w", err)
	}
	return svc.New(cfg.Sub, db, svc.Deps{
		Docker:       docker,
		Hermes:       cfg.HermesImage,
		Image:        cfg.RuntimeImg,
		ModelURL:     cfg.ModelURL,
		TaskURL:      cfg.TaskURL,
		BrokerURL:    cfg.BrokerURL,
		EgressURL:    cfg.EgressURL,
		ToolURL:      cfg.ToolURL,
		Storage:      cfg.Storage,
		Identity:     cfg.IdentityURL,
		SelfKey:      key,
		Network:      cfg.NetworkName,
		Issuer:       issuer,
		ToolKey:      toolKey,
		BrokerIssuer: base64.RawStdEncoding.EncodeToString(brokerKey),
		EdgeTab:      tab.For(cfg.Sub),
		RuntimeEdges: tab.For("harness-runtime"),
		Log:          l,
		Now:          time.Now,
		WorkerPolicy: workers,
	}), nil
}

func serve(ctx context.Context, l *log.L, h http.Handler) error {
	srv := &http.Server{Addr: listenAddr, Handler: h, ReadHeaderTimeout: 5 * time.Second}
	l.Info(ctx, "listening", "addr", listenAddr)
	if err := lifecycle.Serve(ctx, srv, 5*time.Second); err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}
