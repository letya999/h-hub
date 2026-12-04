//go:build hhubdb && libsqlite3

package svc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

func TestDeviceAuthorizationResumesItsProviderScheduleAfterRestart(t *testing.T) {
	t.Parallel()
	s := connectorDeviceOps{connectorOAuthOps{connectorFormTestBroker(t)}}
	now := time.Now()
	s.deps.Now = func() time.Time { return now }
	b, ticket := openDeviceFixture(t, s, now, "", "slow_down")
	checkDeviceAttempt(t, s, b, ticket, &now)
}

func TestExpiredDeviceGrantIsReplacedUnderNewRevision(t *testing.T) {
	t.Parallel()
	s := connectorDeviceOps{connectorOAuthOps{connectorFormTestBroker(t)}}
	now := time.Now()
	s.deps.Now = func() time.Time { return now }
	b, ticket := openDeviceFixture(t, s, now, "", "slow_down")
	req := cv1.StartConnectorOAuthReq{Request: b.Request, Loopback: true, Mode: "device", BrowserTicket: ticket}
	first, err := s.startConnectorOAuth(t.Context(), req)
	if err != nil || first.Device == nil {
		t.Fatalf("open first grant: %v", err)
	}
	original, err := s.loadConnectorForm(t.Context(), b.Request)
	if err != nil || original.attempt.method != "device" || original.attempt.id == "" {
		t.Fatalf("first grant has no device attempt: %v", err)
	}
	foreign := req
	foreign.Mode = "authorization-code"
	if _, err := s.startConnectorOAuth(t.Context(), foreign); !errors.Is(err, herrors.ErrStale) {
		t.Fatalf("another protocol reused the device attempt: %v", err)
	}
	now = time.Unix(first.Device.ExpiresAt, 0)
	if err := s.pollDeviceAuthorization(t.Context()); err != nil {
		t.Fatal(err)
	}
	if state, err := s.connectorFormState(t.Context(), b); err != nil || state.State != "open" {
		t.Fatalf("expired grant published credential state %q: %v", state.State, err)
	}
	second, err := s.startConnectorOAuth(t.Context(), req)
	if err != nil || second.Device == nil || second.Device.ExpiresAt <= first.Device.ExpiresAt {
		t.Fatalf("replace expired grant: %v", err)
	}
	if _, err := s.startConnectorOAuth(t.Context(), req); !errors.Is(err, herrors.ErrStale) {
		t.Fatalf("stale browser action survived device grant replacement: %v", err)
	}
	current, err := s.loadConnectorForm(t.Context(), b.Request)
	if err != nil || current.attempt.id == "" || current.attempt.id == original.attempt.id {
		t.Fatalf("replacement reused the device attempt ID: %v", err)
	}
	var retained bool
	if err := s.db.QueryRowContext(t.Context(), "SELECT EXISTS(SELECT 1 FROM connector_device_attempts WHERE id=?1)", original.attempt.id).Scan(&retained); err != nil || retained {
		t.Fatalf("superseded device grant still has storage: %v", err)
	}
}

func TestDeviceGrantRejectsUnreviewedQRCodeDestination(t *testing.T) {
	t.Parallel()
	s := connectorDeviceOps{connectorOAuthOps{connectorFormTestBroker(t)}}
	b, ticket := openDeviceFixture(t, s, s.deps.Now(), "https://unreviewed.example/activate?code=ONE-TIME", "slow_down")
	req := cv1.StartConnectorOAuthReq{Request: b.Request, BrowserTicket: ticket, Loopback: true, Mode: "device"}
	grant, err := s.startConnectorOAuth(t.Context(), req)
	if herrors.CodeOf(err) != herrors.CodeForbidden || grant.Device != nil {
		t.Fatalf("broker exposed an unreviewed device prompt: %v", err)
	}
	f, err := s.loadConnectorForm(t.Context(), b.Request)
	if err != nil || len(f.deviceLogin) != 0 {
		t.Fatalf("unreviewed device prompt was retained: %v", err)
	}
}

func openDeviceFixture(t *testing.T, s connectorDeviceOps, now time.Time, complete, firstOutcome string) (cv1.ConnectorBinding, string) {
	t.Helper()
	fixture := deviceProviderFixture(t, s, complete, firstOutcome)
	profile := cv1.OAuthProfile{ClientID: "device-client", DeviceAuthorization: fixture.URL + "/device",
		Token: fixture.URL + "/token", Resource: fixture.URL + "/mcp", Issuer: fixture.URL}
	b := cv1.ConnectorBinding{Request: "req-device-poll-proof", Owner: "alice", Space: "test", Recipe: "remote:device@1", Scope: profile.Scope()}
	open, err := s.openConnectorForm(t.Context(), cv1.OpenConnectorFormReq{Binding: b, Loopback: true,
		ExpiresAt: now.Add(time.Minute).Unix(), OAuth: &profile, Callback: "http://127.0.0.1:18719" + ev1.OAuthCallbackRoute})
	if err != nil {
		t.Fatal(err)
	}
	return b, open.BrowserTicket
}

func checkDeviceAttempt(t *testing.T, s connectorDeviceOps, b cv1.ConnectorBinding, ticket string, now *time.Time) {
	t.Helper()
	ctx := t.Context()
	req := cv1.StartConnectorOAuthReq{Request: b.Request, Loopback: true, Mode: "device", BrowserTicket: ticket}
	start, err := s.startConnectorOAuth(ctx, req)
	if err != nil || start.Device == nil || start.Device.UserCode != "ONE-TIME" {
		t.Fatalf("start device authorization: %+v %v", start, err)
	}
	proof := cv1.SubmitConnectorFormReq{Request: b.Request, Loopback: true, BrowserTicket: ticket}
	s = connectorDeviceOps{reopenOAuthBroker(t, s.connectorOAuthOps)}
	view, err := s.connectorFormView(ctx, proof)
	if err != nil || view.Snapshot.Device == nil || *view.Snapshot.Device != *start.Device {
		t.Fatalf("restart lost the paired device prompt: %+v %v", view.Snapshot, err)
	}
	for _, elapsed := range []time.Duration{time.Second, 4 * time.Second, 6 * time.Second} {
		*now = now.Add(elapsed)
		if err := s.pollDeviceAuthorization(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if pending, err := s.connectorFormState(ctx, b); err != nil || pending.State != "open" {
		t.Fatalf("slow_down did not extend the scheduled poll: %+v %v", pending, err)
	}
	*now = now.Add(4 * time.Second)
	if err := s.pollDeviceAuthorization(ctx); err != nil {
		t.Fatal(err)
	}
	state, err := s.connectorFormState(ctx, b)
	if err != nil || state.State != "pending" {
		t.Fatalf("authorized device did not stage a credential for verification: %+v %v", state, err)
	}
	f, err := s.loadConnectorForm(ctx, b.Request)
	if err != nil || len(f.deviceLogin) != 0 {
		t.Fatalf("device code survived credential staging: %v", err)
	}
}

func deviceProviderFixture(t *testing.T, s connectorDeviceOps, complete, firstOutcome string) *httptest.Server {
	t.Helper()
	var polls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in ev1.OAuthProviderReq
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if in.Action == "device-start" {
			httpapi.WriteJSON(w, ev1.OAuthProviderResp{Device: &ev1.DeviceGrant{DeviceCode: "sealed-device-fixture",
				UserCode: "ONE-TIME", VerificationURI: "https://" + r.Host + "/start",
				VerificationURIComplete: complete, Interval: 5, ExpiresIn: 50}})
			return
		}
		if in.Action != "device-poll" || in.DeviceCode != "sealed-device-fixture" {
			t.Error("wrong device was polled")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if polls.Add(1) == 1 {
			httpapi.WriteJSON(w, ev1.OAuthProviderResp{Outcome: firstOutcome})
			return
		}
		httpapi.WriteJSON(w, ev1.OAuthProviderResp{Token: &ev1.OAuthToken{AccessToken: oauthFixtureAccess, TokenType: "Bearer", ExpiresIn: 60}})
	}))
	t.Cleanup(server.Close)
	s.deps.OAuthClient = func(context.Context) (ev1.Client, error) {
		return ev1.Client{HTTP: httpapi.NewClient(server.URL, "")}, nil
	}
	return server
}
