//go:build hhubdb && libsqlite3

package svc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

func TestOAuthRefreshRotatesOnceAndLeasesTheNewAccessToken(t *testing.T) {
	t.Parallel()
	s, binding, now := verifiedRefreshFixture(t)
	before, err := s.loadConnectorForm(t.Context(), binding.Request)
	if err != nil {
		t.Fatal(err)
	}
	starts, release := make(chan struct{}, 2), make(chan struct{})
	var exchanges atomic.Int32
	refreshFixtureProvider(t, s, func(w http.ResponseWriter, r *http.Request, in ev1.OAuthProviderReq) {
		if exchanges.Add(1) != 1 || in.RefreshToken != oauthFixtureRefresh ||
			!strings.HasPrefix(r.Header.Get("Idempotency-Key"), binding.Request+"-oauth-refresh-") {
			t.Error("refresh was repeated or lost its credential generation")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		refreshFixtureReply(w, "rotated.access", "rotated-refresh")
	})
	provider := s.deps.OAuthClient
	s.deps.OAuthClient = func(ctx context.Context) (ev1.Client, error) {
		select {
		case starts <- struct{}{}:
		default:
		}
		return provider(ctx)
	}
	raceOAuthLeases(t, s, binding, starts, release)
	reopened := reopenOAuthBroker(t, s)
	after, err := reopened.loadConnectorForm(t.Context(), binding.Request)
	if err != nil || after.version.id == before.version.id || after.version.account != before.version.account {
		t.Fatalf("refresh did not replace the version in the same account: %v", err)
	}
	now.Add(60)
	refreshFixtureProvider(t, reopened, func(w http.ResponseWriter, _ *http.Request, in ev1.OAuthProviderReq) {
		if in.RefreshToken != "rotated-refresh" {
			t.Error("refresh used a superseded version after restart")
		}
		refreshFixtureReply(w, "second.access", "")
	})
	assertOAuthAccess(t, reopened, binding, "second.access")
}

func raceOAuthLeases(t *testing.T, s connectorOAuthOps, b cv1.ConnectorBinding, starts <-chan struct{}, release chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type result struct {
		lease cv1.AcquireResp
		err   error
	}
	done := make(chan result, 2)
	for range 2 {
		go func() {
			lease, err := s.acquireConnector(ctx, cv1.AcquireConnectorReq{Binding: b})
			done <- result{lease, err}
		}()
	}
	for range 2 {
		select {
		case <-starts:
		case <-ctx.Done():
			t.Fatal("concurrent acquire did not reach refresh")
		}
	}
	close(release)
	for range 2 {
		select {
		case outcome := <-done:
			if outcome.err != nil || len(outcome.lease.Fields) != 1 || outcome.lease.Fields["value"] != "rotated.access" {
				t.Fatalf("concurrent acquire did not receive the new access token: %v", outcome.err)
			}
		case <-ctx.Done():
			t.Fatal("concurrent acquire did not finish")
		}
	}
}

func TestOAuthRefreshTimeoutAfterRestartRequiresFreshConsent(t *testing.T) {
	t.Parallel()
	s, binding, now := verifiedRefreshFixture(t)
	form, err := s.boundConnectorForm(t.Context(), binding)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.claimOAuthRefresh(t.Context(), form); err != nil {
		t.Fatal(err)
	}
	reopened := reopenOAuthBroker(t, s)
	if err := reopened.claimOAuthRefresh(t.Context(), form); herrors.CodeOf(err) != herrors.CodeConflict {
		t.Fatalf("restart permitted replay of a claimed refresh: %v", err)
	}
	deadline := time.Unix(now.Add(21), 0)
	if n, err := oauthMachine.Sweep(t.Context(), reopened.db, deadline, 1, reopened.closeOAuthForm); err != nil || n != 1 {
		t.Fatalf("expire uncertain refresh: %d %v", n, err)
	}
	assertOAuthNeedsConsent(t, reopened, binding)
}

func TestOAuthRefreshRefusalErasesTheRevokedGrant(t *testing.T) {
	t.Parallel()
	s, binding, _ := verifiedRefreshFixture(t)
	var requests atomic.Int32
	refreshFixtureProvider(t, s, func(w http.ResponseWriter, _ *http.Request, _ ev1.OAuthProviderReq) {
		requests.Add(1)
		w.WriteHeader(http.StatusForbidden)
	})
	assertOAuthNeedsConsent(t, s, binding)
	assertOAuthNeedsConsent(t, s, binding)
	if requests.Load() != 1 {
		t.Fatalf("refused refresh was replayed %d times", requests.Load())
	}
}

func assertOAuthNeedsConsent(t *testing.T, s connectorOAuthOps, binding cv1.ConnectorBinding) {
	t.Helper()
	res, err := s.acquireConnector(t.Context(), cv1.AcquireConnectorReq{Binding: binding})
	if res.Lease != "" || err == nil || !strings.Contains(err.Error(), "err.connector-sign-in-again") {
		t.Fatalf("invalid OAuth grant did not require renewed consent: %v", err)
	}
	form, err := s.boundConnectorForm(t.Context(), binding)
	if err != nil || len(form.version.material) != 0 || form.state != "rejected" {
		t.Fatalf("invalid OAuth grant was retained: %v", err)
	}
}

func assertOAuthAccess(t *testing.T, s connectorOAuthOps, binding cv1.ConnectorBinding, want string) {
	t.Helper()
	res, err := s.acquireConnector(t.Context(), cv1.AcquireConnectorReq{Binding: binding})
	if err != nil || len(res.Fields) != 1 || res.Fields["value"] != want {
		t.Fatalf("invalid access lease: %v", err)
	}
}

func verifiedRefreshFixture(t *testing.T) (connectorOAuthOps, cv1.ConnectorBinding, *atomic.Int64) {
	t.Helper()
	s := connectorOAuthOps{connectorFormTestBroker(t)}
	var now atomic.Int64
	now.Store(time.Now().Unix())
	s.deps.Now = func() time.Time { return time.Unix(now.Load(), 0) }
	setOAuthFixture(t, s, func(*http.Request) {})
	binding, callback := openPairedOAuthFixture(t, s)
	if _, err := s.completeConnectorOAuth(t.Context(), callback); err != nil {
		t.Fatal(err)
	}
	settle := cv1.SettleConnectorFormReq{Binding: binding, Outcome: cv1.ConnectorConfirmed}
	if state, err := s.settleConnectorForm(t.Context(), settle); err != nil || state.State != "ready" {
		t.Fatalf("settle verified access: %v", err)
	}
	now.Add(60)
	return s, binding, &now
}

func refreshFixtureProvider(t *testing.T, s connectorOAuthOps, run func(http.ResponseWriter, *http.Request, ev1.OAuthProviderReq)) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in ev1.OAuthProviderReq
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Action != "refresh" ||
			in.ClientID != "fixture-client" || in.Profile.Resource != "https://fixture.example/mcp" {
			t.Error("broker refresh escaped the bound client or resource")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		run(w, r, in)
	}))
	t.Cleanup(server.Close)
	s.deps.OAuthClient = func(context.Context) (ev1.Client, error) {
		return ev1.Client{HTTP: httpapi.NewClient(server.URL, "")}, nil
	}
}

func refreshFixtureReply(w http.ResponseWriter, access, refresh string) {
	httpapi.WriteJSON(w, ev1.OAuthProviderResp{Token: &ev1.OAuthToken{
		AccessToken: access, RefreshToken: refresh, TokenType: "Bearer", ExpiresIn: 60,
	}})
}
