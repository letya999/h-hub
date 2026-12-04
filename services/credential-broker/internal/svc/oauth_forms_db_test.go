//go:build hhubdb && libsqlite3

package svc

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

const oauthFixtureAccess = "fixture.oauth.access"
const oauthFixtureRefresh = "fixture-refresh-secret"

func TestOAuthFormStoresCredentialOnceAcrossConcurrentCallbacks(t *testing.T) {
	t.Parallel()
	s := connectorOAuthOps{connectorFormTestBroker(t)}
	started, release := make(chan struct{}), make(chan struct{})
	var exchanges atomic.Int32
	setOAuthFixture(t, s, func(r *http.Request) {
		if exchanges.Add(1) != 1 {
			t.Error("provider saw a repeated code exchange")
			return
		}
		close(started)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)
	bind, callback := openPairedOAuthFixture(t, s)
	restarted := reopenOAuthBroker(t, s)
	wrong := callback
	wrong.Issuer = "https://other.example"
	if _, err := restarted.completeConnectorOAuth(t.Context(), wrong); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("callback with a foreign issuer was accepted: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := restarted.completeConnectorOAuth(t.Context(), callback)
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("provider exchange did not start")
	}
	if state, err := s.completeConnectorOAuth(t.Context(), callback); err != nil || state.State != "exchanging" {
		t.Fatalf("concurrent callback did not return the recorded claim: %+v %v", state, err)
	}
	waitOAuthCallback(t, release, done)
	checkOAuthCredential(t, restarted, bind, callback)
}

func reopenOAuthBroker(t *testing.T, s connectorOAuthOps) connectorOAuthOps {
	t.Helper()
	db, err := Open(t.Context(), s.deps.DBPath, connectorFormTestKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return connectorOAuthOps{connectorFormOps{New(s.sub, db, s.deps, nil)}}
}

func waitOAuthCallback(t *testing.T, release chan struct{}, done <-chan error) {
	t.Helper()
	select {
	case release <- struct{}{}:
	case <-time.After(5 * time.Second):
		t.Fatal("provider exchange did not release")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("provider exchange did not complete")
	}
}

func checkOAuthCredential(t *testing.T, s connectorOAuthOps, bind cv1.ConnectorBinding, callback cv1.CompleteConnectorOAuthReq) {
	t.Helper()
	if state, err := s.completeConnectorOAuth(t.Context(), callback); err != nil || state.State != "pending" {
		t.Fatalf("completed callback replay did not read the result: %+v %v", state, err)
	}
	callback.Code = "foreign-code"
	if _, err := s.completeConnectorOAuth(t.Context(), callback); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("modified replay was accepted: %v", err)
	}
	f, err := s.loadConnectorForm(t.Context(), bind.Request)
	if err != nil || f.state != "pending" || len(f.oauthLogin) != 0 || len(f.version.material) == 0 ||
		bytes.Contains(f.version.material, []byte(oauthFixtureRefresh)) || bytes.Contains(f.version.material, []byte(oauthFixtureAccess)) {
		t.Fatalf("OAuth credential or consumed login not safely stored: %v", err)
	}
	lease, err := s.acquireConnector(t.Context(), cv1.AcquireConnectorReq{Binding: bind, Verify: true})
	if err != nil || len(lease.Fields) != 1 || lease.Fields["value"] != oauthFixtureAccess {
		t.Fatalf("OAuth verification lease disclosed the wrong fields: %v", err)
	}
	if _, err := s.acquireConnector(t.Context(), cv1.AcquireConnectorReq{Binding: bind}); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("unverified OAuth credential was usable: %v", err)
	}
}

func TestOAuthFormExpiryErasesUnspentLogin(t *testing.T) {
	t.Parallel()
	s := connectorOAuthOps{connectorFormTestBroker(t)}
	now := time.Now().Truncate(time.Second)
	s.deps.Now = func() time.Time { return now }
	setOAuthFixture(t, s, func(*http.Request) { t.Error("expired login reached the provider") })
	bind, callback := openPairedOAuthFixture(t, s)
	now = now.Add(time.Minute)
	n, err := connectorFormMachine.Sweep(t.Context(), s.db, now, 10, clearConnectorIntake)
	if err != nil || n != 1 {
		t.Fatalf("OAuth deadline sweep: %d %v", n, err)
	}
	f, err := s.loadConnectorForm(t.Context(), bind.Request)
	if err != nil || f.state != "expired" || f.attempt.id != "" || len(f.oauthLogin) != 0 || len(f.ticket) != 0 {
		t.Fatalf("expired OAuth form retained data: %v", err)
	}
	if _, err := s.completeConnectorOAuth(t.Context(), callback); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("expired OAuth callback: %v", err)
	}
}

func openPairedOAuthFixture(t *testing.T, s connectorOAuthOps) (cv1.ConnectorBinding, cv1.CompleteConnectorOAuthReq) {
	t.Helper()
	const origin = "https://fixture.example"
	p := cv1.OAuthProfile{Resource: origin + "/mcp", Issuer: origin, Authorization: origin + "/authorize",
		Token: origin + "/token", Registration: origin + "/register", IssuerInCallback: true}
	b := cv1.ConnectorBinding{Request: "req-oauth-sqlcipher", Owner: "alice", Space: "a", Recipe: "remote:fixture@1", Scope: p.Scope()}
	open := cv1.OpenConnectorFormReq{Binding: b, Principal: connectorTestPrincipal, Loopback: true,
		ExpiresAt: s.deps.Now().Add(time.Minute).Unix(), OAuth: &p, Callback: "http://127.0.0.1:18719" + ev1.OAuthCallbackRoute}
	form, err := s.openConnectorForm(t.Context(), open)
	if err != nil {
		t.Fatal(err)
	}
	start := cv1.StartConnectorOAuthReq{Request: b.Request, Loopback: true}
	if _, err := s.startConnectorOAuth(t.Context(), start); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("OAuth form started without proof: %v", err)
	}
	start.BrowserTicket = form.BrowserTicket
	plain := cv1.SubmitConnectorFormReq{Request: b.Request, BrowserTicket: form.BrowserTicket, Loopback: true, Ciphertext: []byte("unapproved-key")}
	if _, err := s.submitConnectorForm(t.Context(), plain); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("plain input bypassed OAuth: %v", err)
	}
	link, err := s.startConnectorOAuth(t.Context(), start)
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := s.startConnectorOAuth(t.Context(), start)
	if err != nil || repeat != link {
		t.Fatalf("paired browser retry did not receive the same login: %v", err)
	}
	u, err := url.Parse(link.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	return b, cv1.CompleteConnectorOAuthReq{State: u.Query().Get("state"), Code: "fixture-code", Issuer: p.Issuer}
}

func setOAuthFixture(t *testing.T, s connectorOAuthOps, onExchange func(*http.Request)) {
	t.Helper()
	var registrations atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in ev1.OAuthProviderReq
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error("decode OAuth fixture request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch in.Action {
		case "register":
			if registrations.Add(1) != 1 {
				t.Error("repeat pairing registered a second client")
			}
			httpapi.WriteJSON(w, ev1.OAuthProviderResp{ClientID: "fixture-client"})
		case "exchange":
			onExchange(r)
			httpapi.WriteJSON(w, ev1.OAuthProviderResp{Token: &ev1.OAuthToken{AccessToken: oauthFixtureAccess,
				RefreshToken: oauthFixtureRefresh, TokenType: "Bearer", ExpiresIn: 60}})
		default:
			t.Errorf("unexpected provider request %q", in.Action)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	s.deps.OAuthClient = func(context.Context) (ev1.Client, error) {
		return ev1.Client{HTTP: httpapi.NewClient(server.URL, "")}, nil
	}
}
