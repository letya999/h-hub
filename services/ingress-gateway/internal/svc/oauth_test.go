package svc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
)

func TestLocalOAuthAuthorizationRequiresLocalForm(t *testing.T) {
	t.Parallel()
	const loopback = "http://127.0.0.1:18719"
	for _, tc := range []struct {
		link, form string
		allowed    bool
	}{
		{"http://127.0.0.1:18765/authorize?state=fixture", loopback, true},
		{"http://127.0.0.1:18765/authorize?state=fixture", "", false},
		{"http://192.168.10.2:18765/authorize?state=fixture", loopback, false},
		{"http://127.0.0.1:18765@outside.example/authorize", loopback, false},
		{"https://provider.example/authorize?state=fixture", "", true},
	} {
		u, err := url.Parse(tc.link)
		if err != nil || validAuthorizationURL(u, tc.form) != tc.allowed {
			t.Errorf("authorization location %s: expected allowed=%t", tc.link, tc.allowed)
		}
	}
}

func TestOAuthFormAcceptsProofWithoutATokenField(t *testing.T) {
	t.Parallel()
	const origin = "http://127.0.0.1:18719"
	const path = "/connector-form/req-fixture-login?flow=oauth&lang=ru"
	get := httptest.NewRequest(http.MethodGet, origin+path, nil)
	get.SetPathValue("request", "req-fixture-login")
	page := httptest.NewRecorder()
	renderForm(page, get, true)
	if page.Code != http.StatusOK || strings.Contains(page.Body.String(), `<input`) || !strings.Contains(page.Body.String(), "Начать вход") {
		t.Fatal("OAuth form did not render a sign-in button without secret fields")
	}
	post := httptest.NewRequest(http.MethodPost, origin+path, strings.NewReader(`{"BrowserTicket":"fixture"}`))
	post.SetPathValue("request", "req-fixture-login")
	post.Header.Set("Origin", origin)
	post.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	startOAuthForm(w, post, origin, func(_ context.Context, in cv1.StartConnectorOAuthReq) (cv1.StartConnectorOAuthResp, error) {
		want := cv1.StartConnectorOAuthReq{Request: "req-fixture-login", BrowserTicket: "fixture", Loopback: true}
		if in != want {
			t.Error("OAuth start forwarded the wrong form proof")
		}
		return cv1.StartConnectorOAuthResp{AuthorizationURL: "https://issuer.example/authorize?state=fixture"}, nil
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "https://issuer.example/authorize") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("OAuth start lost the authorized response")
	}
}

func TestOAuthReturnRemovesCodeAndStateFromResult(t *testing.T) {
	t.Parallel()
	const host = "127.0.0.1:18719"
	for _, tc := range []struct {
		name, endpoint, query, location string
		status                          int
	}{
		{"valid", host, "state=fixture-state&code=fixture-code&iss=https%3A%2F%2Fissuer.example", "/connector-form/req-fixture-login", http.StatusSeeOther},
		{"duplicate", host, "state=fixture-state&code=fixture-code&code=duplicate", oauthFinished, http.StatusSeeOther},
		{"foreign origin", "other.example", "state=fixture-state&code=fixture-code", "", http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := httptest.NewRequest(http.MethodGet, "http://"+tc.endpoint+"/connector-oauth/callback?"+tc.query, nil)
			w := httptest.NewRecorder()
			finishOAuth(w, r, host, func(_ context.Context, in cv1.CompleteConnectorOAuthReq) (cv1.ConnectorFormState, error) {
				want := cv1.CompleteConnectorOAuthReq{State: "fixture-state", Code: "fixture-code", Issuer: "https://issuer.example", Method: "GET"}
				if tc.name != "valid" || in != want {
					t.Error("browser callback forwarded an invalid grant")
				}
				return cv1.ConnectorFormState{State: "pending", Request: "req-fixture-login"}, nil
			})
			if w.Code != tc.status || w.Header().Get("Location") != tc.location || w.Header().Get("Referrer-Policy") != "no-referrer" ||
				strings.Contains(w.Body.String(), "fixture-code") || strings.Contains(w.Body.String(), "fixture-state") {
				t.Fatal("unexpected OAuth return status or reflected credential")
			}
		})
	}
}
