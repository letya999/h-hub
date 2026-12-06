// egress-gateway mediates authenticated outbound tool requests.
package main

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	"github.com/letya999/h-hub/services/egress-gateway/internal/config"
	"github.com/letya999/h-hub/services/egress-gateway/internal/svc"
	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/edges"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/log"
	"github.com/letya999/h-hub/shared/peertls"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	l := log.New("egress-gateway", os.Stderr)
	if err := run(ctx); err != nil {
		l.Error(ctx, "fatal", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cfg, err := config.Env()
	if err != nil {
		return fmt.Errorf("configure tool egress: %w", err)
	}
	issuer, err := auth.LoadPublicKey(filepath.Join(cfg.Keys, "pubs", "identity-hub.pub"))
	if err != nil {
		return fmt.Errorf("identity issuer: %w", err)
	}
	raw, err := os.ReadFile(filepath.Join(cfg.Keys, "edges"))
	if err != nil {
		return fmt.Errorf("service edges: %w", err)
	}
	tab, err := edges.Parse(string(raw))
	if err != nil {
		return fmt.Errorf("service edges: %w", err)
	}
	key, err := auth.LoadPrivateKey(filepath.Join(cfg.Keys, "service.key"))
	if err != nil {
		return fmt.Errorf("egress service key: %w", err)
	}
	credentials, err := configureCredentials(cfg, key)
	if err != nil {
		return err
	}
	return serve(ctx, httpapi.ServiceVerifier(issuer, cfg.Sub, tab, time.Now), credentials)
}

func serve(ctx context.Context, verify httpapi.Verifier, credentials svc.Credentials) error {
	if err := svc.PrepareCredentialFiles(); err != nil {
		return fmt.Errorf("prepare credential file delivery: %w", err)
	}
	server := &http.Server{Addr: "egress-control:9000", ReadHeaderTimeout: 5 * time.Second,
		Handler: svc.Mux(verify, credentials)}
	protected := []string{"ReadCatalog", "ResolveImage", "RemoteMCP", "ConnectorRead", "OAuthProvider", "SSHExec", "FileExec", "WebSearch"}
	errCh := make(chan error, 2)
	go func() {
		errCh <- credentials.Peer.Serve(ctx, server, protected)
	}()
	go func() {
		errCh <- svc.ServeConnectProxy(ctx, credentials)
	}()
	if err := <-errCh; err != nil {
		return fmt.Errorf("serve egress: %w", err)
	}
	return nil
}

func configureCredentials(cfg config.C, key ed25519.PrivateKey) (svc.Credentials, error) {
	private, err := svc.ReviewedPrivateMCP(cfg.PrivateMCP)
	if err != nil {
		return svc.Credentials{}, fmt.Errorf("private MCP route: %w", err)
	}
	local, err := svc.ReviewedLocalMCP(cfg.LocalMCP)
	if err != nil {
		return svc.Credentials{}, fmt.Errorf("local MCP routes: %w", err)
	}
	reviewer, err := auth.LoadPublicKey(filepath.Join(cfg.Keys, "pubs", "tool-hub.pub"))
	if err != nil {
		return svc.Credentials{}, fmt.Errorf("load catalog review key: %w", err)
	}
	sshPeers, err := svc.ReviewedPrivatePeers(cfg.PrivateSSH)
	if err != nil {
		return svc.Credentials{}, fmt.Errorf("private SSH routes: %w", err)
	}
	connectPeers, err := svc.ReviewedPrivatePeers(cfg.PrivateConnect)
	if err != nil {
		return svc.Credentials{}, fmt.Errorf("private CONNECT routes: %w", err)
	}
	peer, err := peertls.Load(cfg.Keys)
	if err != nil {
		return svc.Credentials{}, fmt.Errorf("configure egress peer TLS: %w", err)
	}
	return svc.Credentials{Tokens: idv1.NewServiceTokens(cfg.Identity, cfg.Sub, key, time.Now), Broker: cfg.Broker,
		Private: private, Local: local, Catalog: cfg.CatalogSources, Reviewer: reviewer,
		PrivateSSH: sshPeers, PrivateConnect: connectPeers, WebSearch: cfg.WebSearch, Peer: peer, FormHost: cfg.FormHost}, nil
}
