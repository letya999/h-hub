package httpapi

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/edges"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestServiceEdgeBindsTheCertificateToTheBearerAndOperation(t *testing.T) {
	t.Parallel()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(envelope{Sub: "ingress-gateway", Aud: []string{"credential-broker"}, Exp: time.Now().Add(time.Minute).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.Sign(key, "service", payload)
	if err != nil {
		t.Fatal(err)
	}
	table := edges.Table{"credential-broker": {"ingress-gateway": {"SubmitConnectorForm": true}}}
	verify := ServiceVerifier(pub, "credential-broker", table, time.Now)
	for _, tc := range []struct {
		operation, peer string
		allowed         bool
	}{
		{"SubmitConnectorForm", "ingress-gateway", true},
		{"SubmitConnectorForm", "tool-hub", false},
		{"AcquireConnector", "ingress-gateway", false},
	} {
		r := httptest.NewRequest(http.MethodPost, "https://broker.example/v1/"+tc.operation, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		cert := &x509.Certificate{DNSNames: []string{tc.peer}}
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
		_, err := verify(r)
		if tc.allowed && err != nil || !tc.allowed && herrors.CodeOf(err) != herrors.CodeForbidden {
			t.Errorf("operation %s from %s: %v", tc.operation, tc.peer, err)
		}
	}
}
