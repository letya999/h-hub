package peertls

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/letya999/h-hub/shared/testkit"
)

func TestCredentialPeerRequiresCertificateFromInstallation(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.credential-peer-tls.peer-identity")
	authority := tlsTestKey(t)
	broker := tlsTestIdentity(t, "credential-broker", authority)
	ingress := tlsTestIdentity(t, "ingress-gateway", authority)
	foreign := tlsTestIdentity(t, "ingress-gateway", tlsTestKey(t))
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.PeerCertificates[0].DNSNames[0] != "ingress-gateway" {
			t.Error("unexpected certificate identity")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert,
		ClientCAs: broker.ca, Certificates: []tls.Certificate{broker.cert}}
	server.StartTLS()
	t.Cleanup(server.Close)
	for _, tc := range []struct {
		keys []tls.Certificate
		peer string
		pass bool
	}{
		{[]tls.Certificate{ingress.cert}, "credential-broker", true},
		{nil, "credential-broker", false},
		{[]tls.Certificate{foreign.cert}, "credential-broker", false},
		{[]tls.Certificate{ingress.cert}, "tool-hub", false},
	} {
		wire := &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13,
			RootCAs: broker.ca, ServerName: tc.peer, Certificates: tc.keys}}
		res, err := (&http.Client{Transport: wire}).Get(server.URL)
		if !tc.pass {
			testkit.Deny(t, "adr.credential-peer-tls.peer-identity", err != nil)
		}
		if (err == nil) != tc.pass {
			t.Errorf("unexpected TLS result for %s: %v", tc.peer, err)
		}
		if res != nil {
			if err := res.Body.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func tlsTestIdentity(t *testing.T, name string, ca ed25519.PrivateKey) *Identity {
	t.Helper()
	dir := t.TempDir()
	if err := Issue(dir, name, ca, tlsTestKey(t), time.Now()); err != nil {
		t.Fatal(err)
	}
	out, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func tlsTestKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}
