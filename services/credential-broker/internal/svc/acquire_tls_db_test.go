//go:build hhubdb && libsqlite3

package svc

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/edges"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/peertls"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestEgressRequiresPeerTLSForOAuthClientSecret(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.credential-peer-tls.peer-identity")
	const egress, broker = "egress-gateway", "credential-broker"
	const ref = "cred://builtin/platform/oauth-fixture"
	s := connectorFormTestBroker(t)
	issuer, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s.deps.Issuer, s.deps.EdgeTab = issuer, edges.Table{broker: {egress: {"Acquire": true}}}
	s.deps.AcquireRefs = map[string]map[string]bool{egress: {ref: true}}
	secret := rand.Text()
	if _, err := s.storeSecretValue(t.Context(), ref, "oauth-fixture", secret); err != nil {
		t.Fatal(err)
	}
	token, err := auth.Sign(key, "service", fmt.Appendf(nil, `{"sub":%q,"aud":[%q],"exp":%d}`, egress, broker, time.Now().Add(time.Minute).Unix()))
	if err != nil {
		t.Fatal(err)
	}
	plain := httptest.NewServer(s.Mux())
	t.Cleanup(plain.Close)
	client := cv1.Client{T: cv1.HTTP{C: httpapi.NewClient(plain.URL, token)}}
	res, err := client.Acquire(t.Context(), cv1.AcquireReq{Ref: ref})
	testkit.Deny(t, "adr.credential-peer-tls.peer-identity", herrors.CodeOf(err) == herrors.CodeForbidden && res.Lease == "" && len(res.Fields) == 0)
	client = tlsAcquireClient(t, s.Mux(), token, key)
	if got, err := client.Acquire(t.Context(), cv1.AcquireReq{Ref: ref}); err != nil || got.Fields["value"] != secret {
		t.Fatalf("authenticated TLS lease was refused: %v", err)
	}
}

func tlsAcquireClient(t *testing.T, handler http.Handler, token string, authority ed25519.PrivateKey) cv1.Client {
	t.Helper()
	broker, pool := issueAcquireTestCert(t, "credential-broker", authority)
	egress, _ := issueAcquireTestCert(t, "egress-gateway", authority)
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool, Certificates: []tls.Certificate{broker}}
	server.StartTLS()
	t.Cleanup(server.Close)
	wire := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool,
		ServerName: "credential-broker", Certificates: []tls.Certificate{egress}}}
	t.Cleanup(wire.CloseIdleConnections)
	return cv1.Client{T: cv1.HTTP{C: httpapi.NewClientTransport(server.URL, token, 5*time.Second, wire)}}
}

func issueAcquireTestCert(t *testing.T, service string, authority ed25519.PrivateKey) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := peertls.Issue(dir, service, authority, key, time.Now()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "tls")
	cert, err := tls.LoadX509KeyPair(filepath.Join(path, "peer.pem"), filepath.Join(path, "peer.key"))
	if err != nil {
		t.Fatal(err)
	}
	ca, err := os.ReadFile(filepath.Join(path, "ca.pem"))
	pool := x509.NewCertPool()
	if err != nil || !pool.AppendCertsFromPEM(ca) {
		t.Fatalf("load fixture authority: %v", err)
	}
	return cert, pool
}
