package peertls

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/lifecycle"
)

const Port = "9443"

type Identity struct {
	ca   *x509.CertPool
	cert tls.Certificate
}

func Load(dir string) (*Identity, error) {
	dir = filepath.Join(dir, "tls")
	cert, err := tls.LoadX509KeyPair(filepath.Join(dir, "peer.pem"), filepath.Join(dir, "peer.key"))
	if err != nil {
		return nil, fmt.Errorf("load peer identity: %w", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "ca.pem"))
	if err != nil {
		return nil, fmt.Errorf("load peer CA: %w", err)
	}
	ca := x509.NewCertPool()
	if !ca.AppendCertsFromPEM(raw) {
		return nil, fmt.Errorf("peer CA is malformed")
	}
	return &Identity{ca: ca, cert: cert}, nil
}

func (i *Identity) Client(base, peer, token string, timeout time.Duration) *httpapi.Client {
	if i == nil {
		return httpapi.NewClientTimeout(base, token, timeout)
	}
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || !Participates(peer) {
		return httpapi.NewClientTransport("https://invalid.local", token, timeout, peerTransport{})
	}
	host := net.JoinHostPort(u.Hostname(), Port)
	wire := &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS13, RootCAs: i.ca, ServerName: peer, Certificates: []tls.Certificate{i.cert},
	}}
	return httpapi.NewClientTransport("https://"+host, token, timeout, peerTransport{host: host, wire: wire})
}

type peerTransport struct {
	host string
	wire *http.Transport
}

func (p peerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if p.wire == nil || r.URL.Scheme != "https" || r.URL.Host != p.host {
		return nil, fmt.Errorf("refused request outside the authenticated service endpoint")
	}
	wrappedValue, operationErr := p.wire.RoundTrip(r)
	return wrappedValue, herrors.Context("round trip", operationErr)
}

func (i *Identity) Serve(ctx context.Context, plain *http.Server, protected []string) error {
	host := (&url.URL{Host: plain.Addr}).Hostname()
	tlsServer := &http.Server{Addr: net.JoinHostPort(host, Port), Handler: plain.Handler, ReadHeaderTimeout: plain.ReadHeaderTimeout,
		ReadTimeout: plain.ReadTimeout, WriteTimeout: plain.WriteTimeout, TLSConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: i.ca, Certificates: []tls.Certificate{i.cert},
		}}
	plain.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slices.Contains(protected, path.Base(r.URL.Path)) {
			http.Error(w, "authenticated transport required", http.StatusForbidden)
			return
		}
		tlsServer.Handler.ServeHTTP(w, r)
	})
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		defer cancel()
		done <- lifecycle.Serve(ctx, tlsServer, 5*time.Second)
	}()
	err := lifecycle.Serve(ctx, plain, 5*time.Second)
	cancel()
	return errors.Join(err, <-done)
}
