package oauth

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

func fixtureProvider(t *testing.T, f func(ev1.OAuthProviderReq, string) ev1.OAuthProviderResp) ev1.Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/"+ev1.OAuthProviderOp, func(w http.ResponseWriter, r *http.Request) {
		var req ev1.OAuthProviderReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error("unexpected OAuth transport request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		httpapi.WriteJSON(w, f(req, r.Header.Get("Idempotency-Key")))
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return ev1.Client{HTTP: httpapi.NewClient(s.URL, "")}
}

func TestLoginBindsPKCEAndExchangeToTheApproval(t *testing.T) {
	t.Parallel()
	start, now := fixtureStart()
	login, link, err := Begin(t.Context(), fixtureRegistration(t, start), start, now)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(login.Verifier))
	want := url.Values{"client_id": {"fixture-client"}, "response_type": {"code"}, "state": {login.State},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"resource": {start.Profile.Resource}, "redirect_uri": {start.Callback}, "scope": {"data:read"}}
	if !reflect.DeepEqual(parsed.Query(), want) || parsed.Scheme+"://"+parsed.Host+parsed.Path != start.Profile.Authorization ||
		len(login.State) < 43 || login.State == login.Verifier {
		t.Fatal("consent link omitted its approved resource, scopes, pairing, or PKCE parameters")
	}
	token := &ev1.OAuthToken{AccessToken: "fixture-only", ExpiresIn: 90}
	provider := fixtureProvider(t, func(r ev1.OAuthProviderReq, key string) ev1.OAuthProviderResp {
		want := ev1.OAuthProviderReq{Profile: start.Profile, Action: "exchange", ClientID: "fixture-client",
			Callback: start.Callback, Code: "fixture-code", Verifier: login.Verifier}
		if key != start.Binding.Request+"-oauth-exchange-0" || !reflect.DeepEqual(r, want) {
			t.Error("exchange lost its approved login binding")
		}
		return ev1.OAuthProviderResp{Token: token}
	})
	got, err := login.Exchange(t.Context(), provider, Return{State: login.State, Code: "fixture-code", Issuer: start.Profile.Issuer}, now)
	if err != nil || !reflect.DeepEqual(got, token) {
		t.Fatalf("exchange on the approved login failed: %v", err)
	}
}

func TestLoginRejectsWrongCallbackBeforeContactingProvider(t *testing.T) {
	t.Parallel()
	start, now := fixtureStart()
	login, _, err := Begin(t.Context(), fixtureRegistration(t, start), start, now)
	if err != nil {
		t.Fatal(err)
	}
	blocked := fixtureProvider(t, func(ev1.OAuthProviderReq, string) ev1.OAuthProviderResp {
		t.Error("invalid callback contacted the token server")
		return ev1.OAuthProviderResp{}
	})
	for _, r := range []Return{{State: "wrong", Code: "fixture", Issuer: start.Profile.Issuer},
		{State: login.State, Code: "fixture", Issuer: "https://elsewhere.example"}, {State: login.State, Code: "fixture"}} {
		if _, err := login.Exchange(t.Context(), blocked, r, now); !errors.Is(err, ErrBinding) {
			t.Fatalf("invalid callback returned %v", err)
		}
	}
	r := Return{State: login.State, Code: "fixture", Issuer: start.Profile.Issuer}
	if _, err := login.Exchange(t.Context(), blocked, r, start.ExpiresAt); !errors.Is(err, ErrBinding) {
		t.Fatalf("expired callback returned %v", err)
	}
	login.Profile.Scopes = []string{"data:write"}
	if _, err := login.Exchange(t.Context(), blocked, r, now); !errors.Is(err, ErrBinding) {
		t.Fatalf("changed approval returned %v", err)
	}
}

func fixtureStart() (Start, time.Time) {
	now := time.Unix(1_800_000_000, 0)
	const host = "https://fixture.example"
	p := ev1.RemoteOAuth{Resource: host + "/mcp", Issuer: host, Authorization: host + "/authorize",
		Token: host + "/token", Registration: host + "/register", Scopes: []string{"data:read"}, IssuerInCallback: true}
	b := cv1.ConnectorBinding{Request: "req-fixture-login", Owner: "owner", Space: "space", Recipe: "remote:fixture@1", Scope: p.Scope()}
	return Start{Binding: b, Profile: p, Callback: "http://127.0.0.1:18719" + ev1.OAuthCallbackRoute, ExpiresAt: now.Add(time.Minute)}, now
}

func fixtureRegistration(t *testing.T, start Start) ev1.Client {
	t.Helper()
	return fixtureProvider(t, func(r ev1.OAuthProviderReq, key string) ev1.OAuthProviderResp {
		if r.Action != "register" || r.Callback != start.Callback || r.Profile.Scope() != start.Binding.Scope ||
			key != start.Binding.Request+"-oauth-register-0" {
			t.Error("registration lost its approved login binding")
		}
		return ev1.OAuthProviderResp{ClientID: "fixture-client"}
	})
}
