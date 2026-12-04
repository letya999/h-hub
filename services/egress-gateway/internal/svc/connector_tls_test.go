package svc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"github.com/letya999/h-hub/shared/testkit"
	"software.sslmate.com/src/go-pkcs12"
)

func TestConnectorMutualTLSPEMAndPKCS12(t *testing.T) {
	t.Parallel()
	pki := newConnectorTestPKI(t)
	pemProfile := ev1.ConnectorTLS{Certificate: "cert", PrivateKey: "key", ServerCA: pki.anchor, RequireHybrid: true}
	bundleProfile := ev1.ConnectorTLS{PKCS12: "bundle", Password: "password", ServerCA: pki.anchor}
	t.Run("pem hybrid", func(t *testing.T) {
		t.Parallel()
		checkTLSCredential(t, pki, pemProfile, []tls.CurveID{tls.X25519MLKEM768}, connectorTLSExpectation{tls.X25519MLKEM768, true})
	})
	t.Run("pkcs12 classical", func(t *testing.T) {
		t.Parallel()
		checkTLSCredential(t, pki, bundleProfile, []tls.CurveID{tls.X25519}, connectorTLSExpectation{tls.X25519, true})
	})
	t.Run("strict hybrid rejects classical", func(t *testing.T) {
		t.Parallel()
		checkTLSCredential(t, pki, pemProfile, []tls.CurveID{tls.X25519}, connectorTLSExpectation{tls.X25519, false})
	})
}

type connectorTestPKI struct {
	anchor string
	roots  *x509.CertPool
	server tls.Certificate
	fields map[string]string
}

func newConnectorTestPKI(t *testing.T) connectorTestPKI {
	t.Helper()
	now := time.Now()
	root := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fixture root"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign}
	ca, rootKey := issueFixtureCertificate(t, root, root, nil)
	server := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: root.NotBefore, NotAfter: root.NotAfter,
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	serverCert, serverKey := issueFixtureCertificate(t, server, ca, rootKey)
	client := &x509.Certificate{SerialNumber: big.NewInt(3), NotBefore: root.NotBefore, NotAfter: root.NotAfter,
		Subject: pkix.Name{CommonName: "fixture client"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	clientCert, clientKey := issueFixtureCertificate(t, client, ca, rootKey)
	key, err := x509.MarshalPKCS8PrivateKey(clientKey)
	if err != nil {
		t.Fatal(err)
	}
	password := rand.Text()
	pfx, err := pkcs12.Modern.Encode(clientKey, clientCert, []*x509.Certificate{ca}, password)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	return connectorTestPKI{base64.StdEncoding.EncodeToString(ca.Raw), roots,
		tls.Certificate{Certificate: [][]byte{serverCert.Raw}, PrivateKey: serverKey},
		map[string]string{"cert": encodeFixturePEM("CERTIFICATE", clientCert.Raw), "key": encodeFixturePEM("PRIVATE KEY", key),
			"bundle": base64.StdEncoding.EncodeToString(pfx), "password": password}}
}

func encodeFixturePEM(kind string, raw []byte) string {
	return base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: raw}))
}

func issueFixtureCertificate(t *testing.T, template, parent *x509.Certificate, signing *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if signing == nil {
		signing = key
	}
	raw, err := x509.CreateCertificate(rand.Reader, template, parent, &key.PublicKey, signing)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key
}

type connectorTLSExpectation struct {
	curve tls.CurveID
	valid bool
}

func checkTLSCredential(t *testing.T, pki connectorTestPKI, profile ev1.ConnectorTLS, curves []tls.CurveID, expected connectorTLSExpectation) {
	t.Helper()
	server := startConnectorTLSPeer(t, pki, curves, expected.curve)
	client, err := clientWithConnectorTLS(&http.Client{Transport: &http.Transport{}, Timeout: 3 * time.Second}, profile, pki.fields)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Do(tlsProbeRequest(t, server.URL))
	if (err == nil) != expected.valid {
		t.Fatalf("unexpected mTLS handshake result: %v", err)
	}
	if err != nil {
		return
	}
	_, readErr := io.Copy(io.Discard, res.Body)
	if err := res.Body.Close(); err != nil || readErr != nil {
		t.Fatalf("consume TLS response: %v %v", readErr, err)
	}
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("unexpected mTLS status %d", res.StatusCode)
	}
}

func startConnectorTLSPeer(t *testing.T, pki connectorTestPKI, curves []tls.CurveID, curve tls.CurveID) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.TLS.CurveID != curve || len(req.TLS.VerifiedChains) == 0 || req.TLS.PeerCertificates[0].Subject.CommonName != "fixture client" {
			t.Error("approved peer did not verify the client certificate or negotiated the wrong key exchange")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{pki.server}, ClientCAs: pki.roots, ClientAuth: tls.RequireAndVerifyClientCert,
		MinVersion: tls.VersionTLS13, CurvePreferences: curves}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

func tlsProbeRequest(t *testing.T, endpoint string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestConnectorMTLSVerificationRequiresProtectedAccess(t *testing.T) {
	t.Parallel()
	const invariant = "adr.credential-application.typed-access"
	testkit.Req(t, invariant)
	pki := newConnectorTestPKI(t)
	access := ev1.ConnectorAccess{
		ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationHTTPRead, Origin: "https://127.0.0.1", Paths: []string{"/data"}},
		ConnectorApplication: ev1.ConnectorApplication{MTLS: &ev1.ConnectorTLS{Certificate: "cert", PrivateKey: "key", ServerCA: pki.anchor}},
		Verification:         &ev1.ConnectorVerification{Path: "/permission", AccountKey: "account", PermissionKey: "permission", Permission: "read"},
	}
	for _, mode := range []tls.ClientAuthType{tls.NoClientCert, tls.RequireAndVerifyClientCert} {
		client := connectorPermissionTLSPeer(t, pki, mode)
		out, err := verifyReviewedAccess(t.Context(), client, access, pki.fields)
		if err != nil {
			t.Fatal(err)
		}
		if mode == tls.NoClientCert {
			testkit.Deny(t, invariant, out.Verification == cv1.ConnectorReviewRequired && out.Account == "")
			continue
		}
		if out.Verification != cv1.ConnectorConfirmed || out.Account != cv1.ProviderAccount("fixture client") {
			t.Fatalf("protected certificate access was not verified: %q", out.Verification)
		}
	}
}

func connectorPermissionTLSPeer(t *testing.T, pki connectorTestPKI, mode tls.ClientAuthType) *http.Client {
	t.Helper()
	peer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, err := io.WriteString(w, `{"account":"fixture client","permission":"read"}`)
		if err != nil {
			t.Error(err)
		}
	}))
	peer.TLS = &tls.Config{Certificates: []tls.Certificate{pki.server}, ClientCAs: pki.roots, ClientAuth: mode, MinVersion: tls.VersionTLS13}
	peer.StartTLS()
	t.Cleanup(peer.Close)
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	return &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, peer.Listener.Addr().String())
	}}}
}
