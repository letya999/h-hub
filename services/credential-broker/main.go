// credential-broker: the installation's secret store. The whole
// database is SQLCipher; values are additionally sealed with the
// envelope KEK held outside the volume (blueprint 2.9).
package main

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	iv1 "github.com/letya999/h-hub/contracts/identity/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/credential-broker/internal/config"
	"github.com/letya999/h-hub/services/credential-broker/internal/svc"
	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/edges"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/log"
	"github.com/letya999/h-hub/shared/peertls"
	"github.com/letya999/h-hub/shared/seal"
)

const listenAddr = ":9000"

var hexKeyRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

func main() {
	l := log.New("credential-broker", os.Stderr)
	if err := run(context.Background(), l, os.Args[1:]); err != nil {
		l.Error(context.Background(), "fatal", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, l *log.L, args []string) error {
	cfg, err := config.Env()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	dbKey, err := readDBKey(cfg.DBKey)
	if err != nil {
		return fmt.Errorf("db key: %w", err)
	}
	db, err := svc.Open(ctx, cfg.DBPath, dbKey)
	if err != nil {
		return fmt.Errorf("db: %w", err)
	}
	defer db.Close() //nolint:errcheck // best-effort close
	sealer, err := seal.Load(cfg.KEKPath)
	if err != nil {
		return fmt.Errorf("seal kek: %w", err)
	}
	issuer, err := auth.LoadPublicKey(filepath.Join(cfg.Keys, "pubs", "identity-hub.pub"))
	if err != nil {
		return fmt.Errorf("issuer key: %w", err)
	}
	edgeData, err := os.ReadFile(filepath.Join(cfg.Keys, "edges"))
	if err != nil {
		return fmt.Errorf("edges: %w", err)
	}
	tab, err := edges.Parse(string(edgeData))
	if err != nil {
		return fmt.Errorf("edges: %w", err)
	}
	opPub, err := auth.LoadPublicKey(filepath.Join(cfg.Keys, "pubs", "operator.pub"))
	if err != nil {
		return fmt.Errorf("operator key: %w", err)
	}
	credentials, err := credentialConfiguration(cfg.Keys)
	if err != nil {
		return err
	}
	key, err := auth.LoadPrivateKey(filepath.Join(cfg.Keys, "service.key"))
	if err != nil {
		return fmt.Errorf("read broker service key: %w", err)
	}
	tokens := iv1.NewServiceTokens(cfg.Peers["identity-hub"], cfg.Sub, key, time.Now)
	peer, err := peertls.Load(cfg.Keys)
	if err != nil {
		return fmt.Errorf("configure broker peer TLS: %w", err)
	}
	s := svc.New(cfg.Sub, db, svc.Deps{
		Issuer: issuer, OperatorPub: opPub, WorkerAttestor: credentials.attestor,
		SelfKey:     key,
		EdgeTab:     tab.For(cfg.Sub),
		AcquireRefs: credentials.refs,
		Sealer:      sealer,
		DBPath:      cfg.DBPath,
		Now:         time.Now,
		OAuthClient: oauthClient(cfg, tokens, peer),
		Progress:    formProgressClient(cfg, tokens, peer),
		CheckGrant:  checkGrantClient(cfg, tokens),
		Sources:     credentials.sources,
	}, l)
	return startBroker(ctx, s, key, args, peer)
}

func startBroker(ctx context.Context, s *svc.Server, key ed25519.PrivateKey, args []string, peer *peertls.Identity) error {
	if len(args) != 0 {
		if err := runRecovery(ctx, s, key, args); err != nil || args[0] != "recovery-serve" {
			return err
		}
	}
	sctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go s.SweepConnectorIntake(sctx)
	return serve(sctx, s.Mux(), peer)
}

func formProgressClient(cfg config.Cfg, tokens *iv1.ServiceTokens, peer *peertls.Identity) func(context.Context, cv1.FormProgressReq) (cv1.ConnectorFormState, error) {
	return func(ctx context.Context, req cv1.FormProgressReq) (cv1.ConnectorFormState, error) {
		token, err := tokens.Token(ctx, "tool-hub")
		if err != nil {
			return cv1.ConnectorFormState{}, fmt.Errorf("authorize connector progress lookup: %w", err)
		}
		return thv1.ConnectorFormProgress(ctx, peer.Client(cfg.Peers["tool-hub"], "tool-hub", token, 4*time.Second), req)
	}
}

type credentialConfig struct {
	refs     map[string]map[string]bool
	sources  *svc.ConnectorSources
	attestor ed25519.PublicKey
}

func credentialConfiguration(keys string) (credentialConfig, error) {
	refs, err := config.AcquireRefs(keys)
	if err != nil {
		return credentialConfig{}, fmt.Errorf("credential policy: %w", err)
	}
	cfg, err := config.ConnectorSources(keys)
	if err != nil {
		return credentialConfig{}, fmt.Errorf("configure connector sources: %w", err)
	}
	sources, err := svc.NewConnectorSources(cfg)
	if err != nil {
		return credentialConfig{}, fmt.Errorf("register credential sources: %w", err)
	}
	attestor, err := auth.LoadPublicKey(filepath.Join(keys, "pubs", "spawn-controller.pub"))
	if err != nil {
		return credentialConfig{}, fmt.Errorf("worker attestor: %w", err)
	}
	return credentialConfig{refs: refs, sources: sources, attestor: attestor}, nil
}

func oauthClient(cfg config.Cfg, tokens *iv1.ServiceTokens, peer *peertls.Identity) func(context.Context) (ev1.Client, error) {
	return func(ctx context.Context) (ev1.Client, error) {
		token, err := tokens.Token(ctx, "egress-gateway")
		if err != nil {
			return ev1.Client{}, fmt.Errorf("authorize OAuth egress: %w", err)
		}
		return ev1.Client{HTTP: peer.Client(cfg.Peers["egress-gateway"], "egress-gateway", token, 16*time.Second)}, nil
	}
}

func checkGrantClient(cfg config.Cfg, tokens *iv1.ServiceTokens) func(context.Context, sv1.CheckGrantReq) (sv1.CheckGrantResp, error) {
	return func(ctx context.Context, r sv1.CheckGrantReq) (sv1.CheckGrantResp, error) {
		token, err := tokens.Token(ctx, "spawn-controller")
		if err != nil {
			return sv1.CheckGrantResp{}, fmt.Errorf("authorize credential grant lookup: %w", err)
		}
		client := sv1.Client{T: sv1.HTTP{C: httpapi.NewClientTimeout(cfg.Peers["spawn-controller"], token, 4*time.Second)}}
		return sv1.CheckGrant(ctx, &client, r)
	}
}

// readDBKey reads the hex database key installed outside the Docker
// volumes (next to the seal KEK). Anything else refuses startup.
func readDBKey(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("db key %s: %w", path, err)
	}
	key := string(b)
	if len(key) > 0 && key[len(key)-1] == '\n' {
		key = key[:len(key)-1]
	}
	if !hexKeyRe.MatchString(key) {
		return "", fmt.Errorf("db key file %s: not 64 lowercase hex chars", path)
	}
	return key, nil
}

func serve(ctx context.Context, h http.Handler, peer *peertls.Identity) error {
	srv := &http.Server{Addr: listenAddr, Handler: h, ReadHeaderTimeout: 5 * time.Second}
	protected := []string{"OpenConnectorForm", "ConnectorFormView", "ConnectorFormAccounts", "SubmitConnectorForm",
		"StartConnectorOAuth", "CompleteConnectorOAuth", "ConnectorFormState", "SettleConnectorForm",
		"ForgetConnectorCredential", "RetireConnectorForm", "AcquireConnector", "ObserveConnectorUse",
		"DecideConnectorBrowser", "RejectConnectorAccount", "SealWorkerCredential"}
	if err := peer.Serve(ctx, srv, protected); err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}
