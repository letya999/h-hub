package svc

import (
	"context"
	"fmt"
	"net/http"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

func Mux(verify httpapi.Verifier, creds Credentials) *http.ServeMux {
	m := http.NewServeMux()
	m.Handle("POST /v1/"+ev1.ReadCatalogOp, operation(verify, creds.readCatalog))
	m.Handle("POST /v1/"+ev1.ResolveImageOp, operation(verify, resolveImage))
	m.Handle("POST /v1/"+ev1.RemoteMCPOp, operation(verify, creds.remoteMCP))
	m.Handle("POST /v1/"+ev1.OAuthProviderOp, operation(verify, creds.remoteOAuthProvider))
	m.Handle("POST /v1/"+ev1.ConnectorReadOp, operation(verify, creds.connectorRead))
	m.Handle("POST /v1/"+ev1.FetchPackageOp, operation(verify, fetchPackage))
	m.Handle("POST /v1/"+ev1.CLITransportOp, operation(verify, creds.gitRead))
	m.Handle("POST /v1/"+ev1.SSHExecOp, operation(verify, creds.sshExec))
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpapi.WriteJSON(w, map[string]string{"status": "ok"})
	})
	return m
}

func operation[R, O any](verify httpapi.Verifier, handle func(context.Context, R) (O, error)) http.HandlerFunc {
	return httpapi.HandleAuth(verify, func(w http.ResponseWriter, r *http.Request, _ httpapi.Principal) error {
		key := r.Header.Get("Idempotency-Key")
		if len(key) == 0 || len(key) > 1024 {
			return herrors.New(herrors.CodeInvalid, "err.missing-input")
		}
		var req R
		if err := httpapi.Decode(r, &req); err != nil {
			return fmt.Errorf("decode egress request: %w", err)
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
