package oauthprovider

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

func TestOIDCProvesSignatureIssuerAudienceAndNonce(t *testing.T) {
	t.Parallel()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwks := oidcFixtureKeys(t, key)
	const issuer, client, nonce = "https://login.example", "fixture-client", "fixture-nonce"
	grant := ev1.OAuthProviderReq{Profile: ev1.RemoteOAuth{Issuer: issuer, JWKS: jwks.URL}, ClientID: client, Nonce: nonce}
	for _, tc := range []struct{ name, issuer, audience, nonce, want string }{
		{"matched", issuer, client, nonce, "fixture-account"},
		{"untrusted issuer", "https://other.example", client, nonce, ""},
		{"untrusted audience", issuer, "other-client", nonce, ""},
		{"untrusted nonce", issuer, client, "other-nonce", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			now := time.Now()
			token := signOIDCFixture(t, key, map[string]any{"iss": tc.issuer, "aud": tc.audience, "nonce": tc.nonce,
				"sub": "fixture-account", "iat": now.Unix(), "exp": now.Add(time.Minute).Unix()})
			got, err := verifyOIDCToken(t.Context(), jwks.Client(), grant, ev1.OAuthToken{IDToken: token})
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("OIDC did not enforce the approved claim: %v", err)
			}
		})
	}
}

func oidcFixtureKeys(t *testing.T, key *rsa.PrivateKey) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpapi.WriteJSON(w, map[string]any{"keys": []map[string]string{{
			"kid": "fixture", "kty": "RSA", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": "AQAB",
		}}})
	}))
	t.Cleanup(server.Close)
	return server
}

func signOIDCFixture(t *testing.T, key *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","kid":"fixture"}`))
	signed := header + "." + base64.RawURLEncoding.EncodeToString(raw)
	digest := sha256.Sum256([]byte(signed))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(signature)
}
