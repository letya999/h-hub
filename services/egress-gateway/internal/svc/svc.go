package svc

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"net/http"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

func Mux(verify httpapi.Verifier, creds Credentials) *http.ServeMux {
	m := http.NewServeMux()
	m.Handle("POST /v1/"+ev1.ReadCatalogOp, operation(verify, creds.readCatalog, nil))
	m.Handle("POST /v1/"+ev1.ResolveImageOp, operation(verify, resolveImage, nil))
	m.Handle("POST /v1/"+ev1.RemoteMCPOp, reviewedOperation(verify, creds.Reviewer, creds.remoteMCP))
	m.Handle("POST /v1/"+ev1.OAuthProviderOp, operation(verify, creds.remoteOAuthProvider, nil))
	m.Handle("POST /v1/"+ev1.ConnectorReadOp, reviewedOperation(verify, creds.Reviewer, creds.connectorRead))
	m.Handle("POST /v1/"+ev1.WebSearchOp, reviewedOperation(verify, creds.Reviewer, creds.webSearch))
	m.Handle("POST /v1/"+ev1.FetchPackageOp, operation(verify, creds.fetchPackage, nil))
	m.Handle("POST /v1/"+ev1.SSHExecOp, reviewedOperation(verify, creds.Reviewer, creds.sshExec))
	m.Handle("POST /v1/"+ev1.FileExecOp, reviewedOperation(verify, creds.Reviewer, creds.fileExec))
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
	})
}

func operation[R, O any](verify httpapi.Verifier, handle func(context.Context, R) (O, error),
	preflight func(string, R) error) http.HandlerFunc {
	return httpapi.HandleAuth(verify, func(w http.ResponseWriter, r *http.Request, _ httpapi.Principal) error {
		key := r.Header.Get("Idempotency-Key")
		if len(key) == 0 || len(key) > 1024 {
			return herrors.New(herrors.CodeInvalid, "err.missing-input")
		}
		var req R
		if err := httpapi.Decode(r, &req); err != nil {
			return fmt.Errorf("decode egress request: %w", err)
		}
		if preflight != nil {
			if err := preflight(key, req); err != nil {
				return err
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		out, err := handle(ctx, req)
		if err != nil {
			return err
		}
		httpapi.WriteJSON(w, out)
		return nil
	})
}
