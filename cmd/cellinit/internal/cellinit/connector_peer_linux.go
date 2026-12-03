//go:build linux

package cellinit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

// The isolated child can reach this loopback server. The server reaches only
// the tool-hub socket for this MCP call and forwards no client headers.
func connectorLoopback(ctx context.Context, key string) (func(), error) {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", wv1.PeerLoopback)
	if err != nil {
		return nil, fmt.Errorf("listen for MCP peer bridge: %w", err)
	}
	socket := wv1.PeerBridgeSocket(wv1.WorkerSocket, key)
	var dialer net.Dialer
	client := &http.Client{Timeout: 16 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socket)
		},
	}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwardConnectorPeer(ctx, client, w, r)
	}), ReadHeaderTimeout: 2 * time.Second, WriteTimeout: 18 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(os.Stderr, "Connector loopback serve failed")
		}
	}()
	return func() {
		if err := srv.Close(); err != nil {
			fmt.Fprintln(os.Stderr, "Connector loopback close failed")
		}
	}, nil
}

func forwardConnectorPeer(ctx context.Context, client *http.Client, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || len(r.URL.RawQuery) > ev1.MaxConnectorQuery || r.URL.RawPath != "" || r.ContentLength != 0 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://bridge", nil)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	req.URL.Path, req.URL.RawQuery = r.URL.Path, r.URL.RawQuery
	resp, err := client.Do(req)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer resp.Body.Close() //nolint:errcheck // response is scoped to the request
	media := resp.Header.Get("Content-Type")
	if media == "" && resp.StatusCode >= 400 {
		w.WriteHeader(resp.StatusCode)
		return
	}
	if media != "application/json" && media != "text/plain" {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", media)
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, io.LimitReader(resp.Body, 128<<10)); err != nil {
		fmt.Fprintln(os.Stderr, "Connector loopback response interrupted")
	}
}
