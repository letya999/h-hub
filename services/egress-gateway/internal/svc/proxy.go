package svc

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	maxConnectTunnels = 32
	maxTunnelBytes    = 16 << 20
)

func connectProxyDial(leases *ProxyLeases, dial func(context.Context, string, string, bool) (net.Conn, error)) http.Handler {
	slots := make(chan struct{}, maxConnectTunnels)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		token := proxyLeaseToken(r)
		registered := leases.get(token)
		if registered.lifetime == nil || registered.lifetime.Err() != nil {
			w.Header().Set("Proxy-Authenticate", `Basic realm="hhub-connect"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		lease := registered.spec
		host, port, err := net.SplitHostPort(r.Host)
		if err != nil || !lease.Allows(host, port) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		deadline := time.Unix(lease.Expires, 0)
		ctx, cancel := context.WithDeadline(r.Context(), deadline)
		defer cancel()
		stop := context.AfterFunc(registered.lifetime, cancel)
		defer stop()
		upstream, err := dial(ctx, host, port, lease.PublicOnly)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		tunnel(ctx, w, upstream, deadline)
	})
}

func proxyLeaseToken(r *http.Request) string {
	head := r.Header.Get("Proxy-Authorization")
	scheme, param, _ := strings.Cut(head, " ")
	if !strings.EqualFold(scheme, "Basic") {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(param)
	if err != nil {
		return ""
	}
	user, password, ok := strings.Cut(string(raw), ":")
	if !ok || user != "lease" {
		return ""
	}
	return password
}

func dialLeased(private map[string]bool) func(context.Context, string, string, bool) (net.Conn, error) {
	return func(ctx context.Context, host, port string, publicOnly bool) (net.Conn, error) {
		addresses, err := resolvePeer(ctx, host, !publicOnly && private["connect="+net.JoinHostPort(host, port)])
		if err != nil {
			return nil, err
		}
		return dialAddresses(ctx, "tcp", port, addresses)
	}
}

func tunnel(ctx context.Context, w http.ResponseWriter, upstream net.Conn, deadline time.Time) {
	defer upstream.Close()
	client, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, func() {
		upstream.Close()
		client.Close()
	})
	defer stop()
	if client.SetDeadline(deadline) != nil || upstream.SetDeadline(deadline) != nil {
		return
	}
	if _, err := buffered.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil || buffered.Flush() != nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.CopyN(upstream, buffered, maxTunnelBytes) //nolint:errcheck // an ended stream closes the tunnel for any result
		upstream.Close()
	}()
	_, _ = io.CopyN(client, upstream, maxTunnelBytes) //nolint:errcheck // an ended stream closes the tunnel for any result
	client.Close()
	<-done
}

// ServeConnectProxy runs the lease-checked CONNECT listener. It is the only
// network path connector workers receive; the service API stays on :9000.
func ServeConnectProxy(ctx context.Context, c Credentials) error {
	server := &http.Server{Addr: ":9080", ReadHeaderTimeout: 5 * time.Second,
		Handler: connectProxyDial(c.ProxyLeases, dialLeased(c.PrivatePeers))}
	go func() {
		<-ctx.Done()
		server.Close() //nolint:errcheck // shutdown releases the listener
	}()
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("serve connector egress proxy: %w", err)
	}
	return nil
}
