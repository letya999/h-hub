package svc

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

// stubSign produces token-shaped strings for the contract suite; the
// real identity service wires shared/auth.Sign with its issuer key.
func stubSign(purpose string, payload []byte) (string, error) {
	return "hhub_" + purpose + "." +
		base64.RawURLEncoding.EncodeToString(payload) + ".stub", nil
}

// TestConformance runs the contract suite against the Fake over real
// HTTP so wire and in-process behavior are checked by one suite.
func TestConformance(t *testing.T) {
	t.Parallel()
	subPub, subKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := func() int64 { return time.Now().Unix() }
	issuer := tokenIssuer{sign: stubSign, kid: "kid-test", pubs: map[string]ed25519.PublicKey{"task-engine": subPub}, now: now}
	fake := idv1.NewFake(issuer.handlers(), stubSign, "kid-test", now)
	idv1.Conformance(t, func(t *testing.T) (*idv1.Client, ed25519.PrivateKey) {
		t.Helper()
		mux := http.NewServeMux()
		for op, h := range idv1.Ops(fake.Handlers()) {
			mux.Handle("/v1/"+op, httpapi.Handle("tk", h))
		}
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)
		return &idv1.Client{T: idv1.HTTP{C: httpapi.NewClient(srv.URL, "tk")}}, subKey
	})
}
