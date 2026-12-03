package v1

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

type WorkerBridge struct {
	Slot int
	Key  string
}

func OpenWorkerBridge(ctx context.Context, call WorkerBridge, fetch func(context.Context, string, string) (ConnectorReadResp, error), report func(error)) (*http.Server, error) {
	socket := wv1.PeerBridgeSocket(wv1.SocketPath(call.Slot), call.Key)
	ln, err := (&net.ListenConfig{}).Listen(ctx, "unix", socket)
	if err != nil {
		return nil, fmt.Errorf("listen on connector bridge: %w", err)
	}
	if err := os.Chmod(socket, 0o666); err != nil {
		return nil, errors.Join(fmt.Errorf("set connector bridge permissions: %w", err), ln.Close())
	}
	srv := &http.Server{Handler: workerBridgeHandler(ctx, fetch), ReadHeaderTimeout: 2 * time.Second, WriteTimeout: 18 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			report(err)
		}
	}()
	return srv, nil
}

func workerBridgeHandler(ctx context.Context, fetch func(context.Context, string, string) (ConnectorReadResp, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || len(r.URL.RawQuery) > MaxConnectorQuery || r.URL.RawPath != "" || !ConnectorRoute(r.URL.Path) || ctx.Err() != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		out, err := fetch(r.Context(), r.URL.Path, r.URL.RawQuery)
		if err != nil || out.Status < 200 || out.Status >= 500 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		body := []byte(out.Body)
		media := "application/json"
		if out.GitRefs != "" {
			body, media = []byte(out.GitRefs), "text/plain"
		}
		w.Header().Set("Content-Type", media)
		w.WriteHeader(out.Status)
		_, _ = w.Write(body) //nolint:errcheck // the worker may close a completed response
	}
}
