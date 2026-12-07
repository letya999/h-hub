package svc

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const fixtureOAuthCallback = "http://127.0.0.1:18719" + ev1.OAuthCallbackRoute

func oauthProviderFixture() ev1.RemoteOAuth {
	return ev1.RemoteOAuth{Resource: fixtureOAuthEndpoint, Issuer: fixtureOAuthOrigin,
		Authorization: fixtureOAuthOrigin + "/authorize", Token: fixtureOAuthOrigin + "/token",
		Registration: fixtureOAuthOrigin + "/register", Scopes: []string{"data:read"}}
}

func TestOAuthProviderRegistersExactPublicCallback(t *testing.T) {
	t.Parallel()
	client := &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
		type registration struct {
			Redirects []string `json:"redirect_uris"`
			Auth      string   `json:"token_endpoint_auth_method"`
			Scope     string   `json:"scope"`
		}
		var in registration
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Fatal(err)
		}
		want := registration{Redirects: []string{fixtureOAuthCallback}, Auth: "none", Scope: "data:read"}
		if r.Method != http.MethodPost || r.URL.String() != fixtureOAuthOrigin+"/register" || !reflect.DeepEqual(in, want) {
			t.Fatalf("unexpected public client registration: %+v", in)
		}
		return oauthFixtureResponse(http.StatusCreated, `{"client_id":"fixture-client","token_endpoint_auth_method":"none",`+
			`"redirect_uris":["`+fixtureOAuthCallback+`"]}`), nil
	})}
	res, err := grantOAuthProvider(t.Context(), client, ev1.OAuthProviderReq{
		Profile: oauthProviderFixture(), Action: "register", Callback: fixtureOAuthCallback}, "")
	if err != nil || res.ClientID != "fixture-client" || res.Token != nil {
		t.Fatalf("public client registration failed: %v", err)
	}
}

func TestOAuthProviderBindsExchangeAndRefreshToResource(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"exchange", "refresh"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			req := fixtureOAuthGrant(action)
			client := &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
				assertOAuthGrantRequest(t, r, req)
				return oauthFixtureResponse(http.StatusOK, `{"access_token":"fixture.bearer","refresh_token":"fixture-refresh-next",`+
					`"token_type":"Bearer","expires_in":3600,"scope":"data:read"}`), nil
			})}
			res, err := grantOAuthProvider(t.Context(), client, req, "")
			if err != nil || res.Token == nil || res.Token.ExpiresIn != 3600 || res.Token.RefreshToken != "fixture-refresh-next" {
				t.Fatalf("token operation failed: %v", err)
			}
		})
	}
}

func TestOAuthProviderRefusesForeignTokenPeersAndRedirects(t *testing.T) {
	t.Parallel()
	client := &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "connector.example.com" {
			t.Fatalf("grant left the approved origin: %q", r.URL.Host)
		}
		out := oauthFixtureResponse(http.StatusTemporaryRedirect, "")
		out.Header.Set("Location", "https://other.example.com/token")
		return out, nil
	})}
	grant := fixtureOAuthGrant("exchange")
	if out, err := grantOAuthProvider(t.Context(), client, grant, ""); err == nil || out.Token != nil {
		t.Fatal("token response redirect was accepted")
	}
	grant.Profile.Token = "https://other.example.com/token"
	if _, err := grantOAuthProvider(t.Context(), client, grant, ""); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("foreign token endpoint returned %v", err)
	}
}

func TestOAuthProviderRefusesUnapprovedGrantedScope(t *testing.T) {
	t.Parallel()
	client := &http.Client{Transport: fixtureTransport(func(*http.Request) (*http.Response, error) {
		return oauthFixtureResponse(http.StatusOK, `{"access_token":"fixture.bearer",`+
			`"token_type":"Bearer","expires_in":3600,"scope":"data:write"}`), nil
	})}
	res, err := grantOAuthProvider(t.Context(), client, fixtureOAuthGrant("refresh"), "")
	if res.Token != nil || herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("unapproved token scope returned %v", err)
	}
}

func fixtureOAuthGrant(action string) ev1.OAuthProviderReq {
	r := ev1.OAuthProviderReq{Profile: oauthProviderFixture(), ClientID: "fixture-client", Action: action}
	if action == "exchange" {
		r.Callback, r.Code, r.Verifier = fixtureOAuthCallback, "fixture-code", strings.Repeat("x", 43)
	} else {
		r.RefreshToken = "fixture-refresh"
	}
	return r
}

func assertOAuthGrantRequest(t *testing.T, r *http.Request, req ev1.OAuthProviderReq) {
	t.Helper()
	if err := r.ParseForm(); err != nil {
		t.Fatal(err)
	}
	if r.Method != http.MethodPost || r.URL.String() != req.Profile.Token {
		t.Fatal("grant did not use the reviewed token endpoint and resource")
	}
	want := url.Values{"resource": {req.Profile.Resource}, "client_id": {req.ClientID}}
	if req.Action == "exchange" {
		want.Set("grant_type", "authorization_code")
		want.Set("redirect_uri", req.Callback)
		want.Set("code_verifier", req.Verifier)
		want.Set("code", req.Code)
	} else {
		want.Set("grant_type", "refresh_token")
		want.Set("refresh_token", req.RefreshToken)
	}
	if !reflect.DeepEqual(r.PostForm, want) {
		t.Fatal("grant omitted a resource, callback, PKCE or scope binding")
	}
}

func oauthFixtureResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}
