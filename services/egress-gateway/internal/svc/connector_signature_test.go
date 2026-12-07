package svc

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
)

func TestReviewedRequestSignatureBindsTargetMethodAndBody(t *testing.T) {
	t.Parallel()
	pub, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	seed := base64.StdEncoding.EncodeToString(private.Seed())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || strings.Contains(string(body), seed) || r.Header.Get("Authorization") != "" {
			t.Error("unexpected signed request body or leaked key")
		}
		checkFixtureSignature(t, pub, r, body)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	transport, err := connectorRequestSigner(&http.Transport{}, ev1.ConnectorSignature{KeyID: "fixture-key"}, seed)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/signed?q=fixture", strings.NewReader(`{"op":"read"}`))
	if err != nil {
		t.Fatal(err)
	}
	client := http.Client{Transport: transport, Timeout: time.Second}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Body.Close(); err != nil || res.StatusCode != http.StatusNoContent {
		t.Fatalf("unexpected signed response: %d %v", res.StatusCode, err)
	}
}

func checkFixtureSignature(t *testing.T, pub ed25519.PublicKey, r *http.Request, body []byte) {
	t.Helper()
	params, ok := strings.CutPrefix(r.Header.Get("Signature-Input"), "hhub=")
	if !ok || !strings.HasPrefix(params, `("@method" "@target-uri" "content-digest");created=`) ||
		!strings.HasSuffix(params, `;keyid="fixture-key";alg="ed25519"`) {
		t.Error("signature used a different RFC 9421 profile")
	}
	sum := sha256.Sum256(body)
	digest := "sha-256=:" + base64.StdEncoding.EncodeToString(sum[:]) + ":"
	if r.Header.Get("Content-Digest") != digest {
		t.Error("content digest differs from the received body")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(strings.TrimPrefix(r.Header.Get("Signature"), "hhub=:"), ":"))
	target := "http://" + r.Host + r.URL.RequestURI()
	base := fmt.Sprintf("\"@method\": %s\n\"@target-uri\": %s\n\"content-digest\": %s\n\"@signature-params\": %s", r.Method, target, digest, params)
	if err != nil || !ed25519.Verify(pub, []byte(base), sig) || ed25519.Verify(pub, []byte(strings.Replace(base, target, target+"-other", 1)), sig) {
		t.Error("signature failed on the approved target or accepted a different one")
	}
}
