package svc

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/log"
	"github.com/letya999/h-hub/shared/secretscan"
)

func Mux(verify httpapi.Verifier, creds Credentials, l *log.L) *http.ServeMux {
	m := http.NewServeMux()
	m.Handle("POST /v1/"+ev1.ReadCatalogOp, operation(verify, creds.readCatalog, nil, l))
	m.Handle("POST /v1/"+ev1.ResolveImageOp, operation(verify, resolveImage, nil, l))
	m.Handle("POST /v1/"+ev1.RemoteMCPOp, reviewedOperation(verify, creds.Reviewer, creds.remoteMCP))
	m.Handle("POST /v1/"+ev1.OAuthProviderOp, operation(verify, creds.remoteOAuthProvider, nil, nil))
	m.Handle("POST /v1/"+ev1.ConnectorReadOp, reviewedOperation(verify, creds.Reviewer, creds.connectorRead))
	m.Handle("POST /v1/"+ev1.WebSearchOp, reviewedOperation(verify, creds.Reviewer, creds.webSearch))
	m.Handle("POST /v1/"+ev1.FetchPackageOp, operation(verify, creds.fetchPackage, nil, l))
	m.Handle("POST /v1/"+ev1.SSHExecOp, reviewedOperation(verify, creds.Reviewer, creds.sshExec))
	m.Handle("POST /v1/"+ev1.FileExecOp, reviewedOperation(verify, creds.Reviewer, creds.fileExec))
	m.Handle("POST /v1/"+ev1.ControlProxyLeaseOp, operation(verify, creds.controlProxyLease, nil, nil))
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpapi.WriteJSON(w, map[string]string{"status": "ok"})
	})
	return m
}

type reviewedDispatch interface {
	VerifyDispatch(ed25519.PublicKey, time.Time, string) error
}

func reviewedOperation[R reviewedDispatch, O any](verify httpapi.Verifier, reviewer ed25519.PublicKey,
	handle func(context.Context, R) (O, error)) http.HandlerFunc {
	return operation(verify, handle, func(key string, req R) error {
		if err := req.VerifyDispatch(reviewer, time.Now(), key); err != nil {
			return fmt.Errorf("verify reviewed dispatch: %w", err)
		}
		return nil
	}, nil)
}

func operation[R, O any](verify httpapi.Verifier, handle func(context.Context, R) (O, error),
	preflight func(string, R) error, l *log.L) http.HandlerFunc {
	return httpapi.HandleAuth(verify, func(w http.ResponseWriter, r *http.Request, _ httpapi.Principal) (err error) {
		key := r.Header.Get("Idempotency-Key")
		ctx := sourceRequestContext(r.Context(), l, key)
		var req R
		defer func() { logSourceRefusal(ctx, l, req, err) }()
		if len(key) == 0 || len(key) > 1024 {
			return herrors.New(herrors.CodeInvalid, "err.missing-input")
		}
		if err := httpapi.Decode(r, &req); err != nil {
			return fmt.Errorf("decode egress request: %w", err)
		}
		if preflight != nil {
			if err := preflight(key, req); err != nil {
				return err
			}
		}
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		out, err := handle(ctx, req)
		if err != nil {
			return err
		}
		httpapi.WriteJSON(w, out)
		return nil
	})
}

func sourceRequestContext(ctx context.Context, l *log.L, key string) context.Context {
	if l != nil && log.RequestID(ctx) == "" && len(key) <= 1024 {
		return log.Correlate(ctx, key)
	}
	return ctx
}

func logSourceRefusal(ctx context.Context, l *log.L, req any, err error) {
	if l == nil || err == nil {
		return
	}
	op, provider, host := sourceLogFields(req)
	refusal := httpapi.Normalize(err)
	l.Info(ctx, "connector source refused", "operation", op, "provider", provider, "host", host,
		"code", refusal.Code, "reason", refusal.Key)
}

func sourceLogFields(req any) (op, provider, host string) {
	switch r := req.(type) {
	case ev1.CatalogReq:
		raw := cmp.Or(r.Source, r.URL)
		if ev1.CatalogOCIAddress(raw) {
			host, _, _ = strings.Cut(raw, "/")
			return ev1.ReadCatalogOp, "oci", host
		}
		provider, _, entryErr := catalogEntry(raw)
		host = sourceHostname(raw)
		if entryErr != nil && host == "github.com" {
			provider = "github"
		}
		return ev1.ReadCatalogOp, cmp.Or(provider, "catalog"), host
	case ev1.ImageReq:
		host, _, _ = strings.Cut(r.Reference, "/")
		if !ev1.CatalogOCIAddress(r.Reference) {
			host = ""
		}
		return ev1.ResolveImageOp, "oci", host
	case wv1.PackageLock:
		return ev1.FetchPackageOp, "package", sourceHostname(r.URL)
	}
	return "", "", ""
}

func sourceHostname(raw string) string {
	u, err := url.Parse(raw)
	if err == nil {
		host := strings.ToLower(u.Hostname())
		if len(host) <= 253 && outboundHost.MatchString(host) && !secretscan.Contains(host) {
			return host
		}
	}
	return ""
}
