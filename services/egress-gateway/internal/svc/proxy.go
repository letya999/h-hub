package svc

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
)

// connectProxy serves the only outbound path connector workers have: a CONNECT
// tunnel to a host and port named in the signed lease the worker presents.
// Everything else — plain HTTP proxying, absent or expired leases, unlisted
// or non-public destinations — is refused.
func connectProxy(pub ed25519.PublicKey, now func() time.Time) http.Handler {
	return connectProxyDial(pub, now, dialLeased(nil))
}

func connectProxyDial(pub ed25519.PublicKey, now func() time.Time, dial func(context.Context, string, string) (net.Conn, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		lease, err := connectLease(pub, now, r)
		if err != nil {
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		host, port, err := net.SplitHostPort(r.Host)
		if err != nil || host == "" || !lease.Allows(host, port) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		upstream, err := dial(r.Context(), host, port)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		tunnel(w, upstream)
	})
}

func connectLease(pub ed25519.PublicKey, now func() time.Time, r *http.Request) (ev1.ProxyLease, error) {
	head := r.Header.Get("Proxy-Authorization")
	scheme, param, _ := strings.Cut(head, " ")
	if !strings.EqualFold(scheme, "Basic") || param == "" {
		return ev1.ProxyLease{}, fmt.Errorf("missing proxy credentials")
	}
	raw, err := base64.StdEncoding.DecodeString(param)
	if err != nil {
		return ev1.ProxyLease{}, fmt.Errorf("invalid proxy credentials")
	}
	user, password, ok := strings.Cut(string(raw), ":")
	if !ok || user != "lease" {
		return ev1.ProxyLease{}, fmt.Errorf("invalid proxy credentials")
	}
	return ev1.OpenProxyLease(pub, password, now()) //nolint:wrapcheck // the lease error carries its reason
}

// dialLeased reaches only public addresses: a lease must never become a path
// back into the installation networks. The single exception is a destination
// the operator explicitly installed as private — exactly like the SSH proof
// route — and even then the name must resolve to private addresses only, so
// the exception can never widen back out to the public internet.
func dialLeased(private map[string]bool) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, host, port string) (net.Conn, error) {
		var addresses []netip.Addr
		var err error
		if private[net.JoinHostPort(host, port)] {
			addresses, err = resolvePrivate(ctx, host)
		} else {
			addresses, err = resolvePublic(ctx, host)
		}
		if err != nil {
			return nil, err
		}
		return dialAddresses(ctx, "tcp", port, addresses)
	}
}

// resolvePrivate mirrors sshAddresses: an operator-installed private route
// must resolve to private addresses exclusively.
func resolvePrivate(ctx context.Context, host string) ([]netip.Addr, error) {
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addresses) == 0 || slices.ContainsFunc(addresses, func(ip netip.Addr) bool { return !ip.Unmap().IsPrivate() }) {
		return nil, fmt.Errorf("private CONNECT peer did not resolve to private addresses")
	}
	return addresses, nil
}

func tunnel(w http.ResponseWriter, upstream net.Conn) {
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		upstream.Close() //nolint:errcheck // refused tunnel teardown
		return
	}
	client, buffered, err := hijacker.Hijack()
	if err != nil {
		upstream.Close() //nolint:errcheck // refused tunnel teardown
		return
	}
	if _, err := fmt.Fprintf(buffered, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil || buffered.Flush() != nil {
		client.Close()   //nolint:errcheck // refused tunnel teardown
		upstream.Close() //nolint:errcheck // refused tunnel teardown
		return
	}
	// The hijacked buffer may already hold bytes the client pipelined past
	// the CONNECT head, so the upstream direction must read through it.
	go relay(upstream, buffered, client, upstream)
	go relay(client, upstream, client, upstream)
}

func relay(dst net.Conn, src io.Reader, closeboth ...net.Conn) {
	io.Copy(dst, src) //nolint:errcheck // a tunnel reports nothing back
	for _, conn := range closeboth {
		conn.Close() //nolint:errcheck // either direction closing tears down the tunnel
	}
}

// ServeConnectProxy runs the lease-checked CONNECT listener. It is the only
// network path connector workers receive; the service API stays on :9000.
func ServeConnectProxy(ctx context.Context, c Credentials) error {
	server := &http.Server{Addr: ":9080", ReadHeaderTimeout: 5 * time.Second,
		Handler: connectProxyDial(c.Reviewer, time.Now, dialLeased(c.PrivateConnect))}
	go func() {
		<-ctx.Done()
		server.Close() //nolint:errcheck // shutdown releases the listener
	}()
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("serve connector egress proxy: %w", err)
	}
	return nil
}
