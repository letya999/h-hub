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

	"github.com/letya999/h-hub/contracts/identity/v1"
	"github.com/letya999/h-hub/services/ingress-gateway/internal/config"
	"github.com/letya999/h-hub/services/ingress-gateway/internal/svc"
	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/lifecycle"
	"github.com/letya999/h-hub/shared/log"
	"github.com/letya999/h-hub/shared/peertls"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx); err != nil {
		log.New("ingress-gateway", os.Stderr).Error(ctx, "fatal", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	c, err := config.Env()
	if err != nil {
		return fmt.Errorf("configure ingress: %w", err)
	}
	key, err := auth.LoadPrivateKey(filepath.Join(c.Keys, "service.key"))
	if err != nil {
		return fmt.Errorf("ingress service key: %w", err)
	}
	tokens := v1.NewServiceTokens(c.Identity, c.Sub, key, time.Now)
	peer, err := peertls.Load(c.Keys)
	if err != nil {
		return fmt.Errorf("configure ingress peer TLS: %w", err)
	}
	server := &http.Server{Addr: ":9000", Handler: svc.Mux(tokens, c.Broker, c.FormOrigin, peer), ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second}
	if err := lifecycle.Serve(ctx, server, 5*time.Second); err != nil {
		return fmt.Errorf("serve ingress: %w", err)
	}
	return nil
}
