//go:build hhubdb && libsqlite3

package svc

import (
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
	"github.com/letya999/h-hub/shared/testkit"
)

const intakeDecisionEvidence = "adr.credential-verdict.awaiting-decision"

func TestUncertainVerificationResumesOnlyThroughTheBoundBrowser(t *testing.T) {
	t.Parallel()
	testkit.Req(t, intakeDecisionEvidence)
	s, req, _ := stagedConnectorIssueFixture(t)
	ctx := t.Context()
	proof := uncertainVerificationFixture(t, s, req.Binding)
	foreign := proof
	foreign.BrowserTicket = "unpaired"
	_, err := s.submitConnectorForm(ctx, foreign)
	testkit.Deny(t, intakeDecisionEvidence, herrors.CodeOf(err) == herrors.CodeForbidden)
	if _, err := s.acquireConnector(ctx, req); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatal("a held draft could be used")
	}
	out, err := s.submitConnectorForm(ctx, proof)
	if err != nil || out.State != "pending" || out.Revision != 1 {
		t.Fatalf("resume the held verification: %+v %v", out, err)
	}
	_, err = s.submitConnectorForm(ctx, proof)
	testkit.Deny(t, intakeDecisionEvidence, herrors.CodeOf(err) == herrors.CodeForbidden)
	verdict := cv1.SettleConnectorFormReq{Binding: req.Binding, Outcome: cv1.ConnectorConfirmed}
	if state, err := s.settleConnectorForm(ctx, verdict); err != nil || state.State != "pending" {
		t.Fatalf("stale verification result changed state: %+v %v", state, err)
	}
	verdict.Revision = out.Revision
	if state, err := s.settleConnectorForm(ctx, verdict); err != nil || state.State != "ready" {
		t.Fatalf("fresh verification did not publish: %+v %v", state, err)
	}
}

func TestUncertainVerificationExpiryDiscardsTheDraft(t *testing.T) {
	t.Parallel()
	testkit.Req(t, intakeDecisionEvidence)
	s, req, _ := stagedConnectorIssueFixture(t)
	ctx := t.Context()
	proof := uncertainVerificationFixture(t, s, req.Binding)
	form, err := s.loadConnectorForm(ctx, req.Binding.Request)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(form.expires+1, 0)
	s.deps.Now = func() time.Time { return now }
	_, err = s.submitConnectorForm(ctx, proof)
	testkit.Deny(t, intakeDecisionEvidence, herrors.CodeOf(err) == herrors.CodeForbidden)
	n, err := connectorFormMachine.Sweep(ctx, s.db, now, 10, clearConnectorIntake)
	if err != nil || n != 1 {
		t.Fatalf("expire the held draft: %d %v", n, err)
	}
	assertDiscardedAccountVersion(t, s, form.version.id)
}

func uncertainVerificationFixture(t *testing.T, s connectorFormOps, b cv1.ConnectorBinding) cv1.SubmitConnectorFormReq {
	t.Helper()
	ctx := t.Context()
	f, err := s.loadConnectorForm(ctx, b.Request)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.deps.Sealer.Open(connectorTicketPurpose, b.Request, f.ticket)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.settleConnectorForm(ctx, cv1.SettleConnectorFormReq{Binding: b, Outcome: cv1.ConnectorUncertain})
	if err != nil || out.State != cv1.FormAwaitingDecision || len(ticket) == 0 {
		t.Fatalf("hold the bound verification: %+v %v", out, err)
	}
	return cv1.SubmitConnectorFormReq{Request: b.Request, BrowserTicket: string(ticket), Loopback: true, RetryIntake: true, Revision: out.Revision}
}

func TestUnknownDevicePollRequiresFreshSignIn(t *testing.T) {
	t.Parallel()
	testkit.Req(t, intakeDecisionEvidence)
	s := connectorDeviceOps{connectorOAuthOps{connectorFormTestBroker(t)}}
	now := time.Now()
	s.deps.Now = func() time.Time { return now }
	b, ticket := openDeviceFixture(t, s, now, "", "unexpected-result")
	req := cv1.StartConnectorOAuthReq{Request: b.Request, Loopback: true, Mode: "device", BrowserTicket: ticket}
	if _, err := s.startConnectorOAuth(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	now = now.Add(6 * time.Second)
	if err := s.pollDeviceAuthorization(t.Context()); err != nil {
		t.Fatal(err)
	}
	proof := cv1.SubmitConnectorFormReq{Request: b.Request, BrowserTicket: ticket, Loopback: true, RetryIntake: true}
	status := proof
	status.StatusOnly = true
	view, err := s.connectorFormView(t.Context(), status)
	if err != nil || view.Snapshot.State != cv1.FormAwaitingDecision || view.Snapshot.Device != nil {
		t.Fatalf("unrecognized reply left the device prompt active: %+v %v", view.Snapshot, err)
	}
	now = now.Add(10 * time.Second)
	if err := s.pollDeviceAuthorization(t.Context()); err != nil {
		t.Fatal(err)
	}
	retry, err := s.submitConnectorForm(t.Context(), proof)
	if err != nil || retry.State != "open" || retry.Revision != 1 {
		t.Fatalf("reset the held device grant: %+v %v", retry, err)
	}
	req.Revision = retry.Revision
	if out, err := s.startConnectorOAuth(t.Context(), req); err != nil || out.Device == nil {
		t.Fatalf("fresh device login did not start: %+v %v", out, err)
	}
}

func TestLostOAuthExchangeRequiresFreshSignIn(t *testing.T) {
	t.Parallel()
	testkit.Req(t, intakeDecisionEvidence)
	s := connectorOAuthOps{connectorFormTestBroker(t)}
	var exchanges atomic.Int32
	setLostExchangeFixture(t, s, &exchanges)
	b, callback := openPairedOAuthFixture(t, s)
	ctx := t.Context()
	for range 2 {
		out, err := s.completeConnectorOAuth(ctx, callback)
		if err != nil || out.State != cv1.FormAwaitingDecision {
			t.Fatalf("read the unknown exchange result: %+v %v", out, err)
		}
	}
	f, err := s.loadConnectorForm(ctx, b.Request)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.deps.Sealer.Open(connectorTicketPurpose, b.Request, f.ticket)
	if err != nil {
		t.Fatal(err)
	}
	proof := cv1.SubmitConnectorFormReq{Request: b.Request, BrowserTicket: string(ticket), Loopback: true, RetryIntake: true}
	out, err := s.submitConnectorForm(ctx, proof)
	if err != nil || out.State != "open" || out.Revision != 1 {
		t.Fatalf("open a new OAuth login: %+v %v", out, err)
	}
	_, err = s.completeConnectorOAuth(ctx, callback)
	testkit.Deny(t, intakeDecisionEvidence, herrors.CodeOf(err) == herrors.CodeForbidden && exchanges.Load() == 1)
	next, err := s.startConnectorOAuth(ctx, cv1.StartConnectorOAuthReq{Request: b.Request, Loopback: true, BrowserTicket: string(ticket), Revision: out.Revision})
	if err != nil {
		t.Fatal(err)
	}
	location, err := url.Parse(next.AuthorizationURL)
	if err != nil || location.Query().Get("state") == callback.State || location.Query().Get("state") == "" {
		t.Fatalf("fresh login reused the consumed challenge: %v", err)
	}
}

func setLostExchangeFixture(t *testing.T, s connectorOAuthOps, exchanges *atomic.Int32) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in ev1.OAuthProviderReq
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if in.Action == "register" {
			httpapi.WriteJSON(w, ev1.OAuthProviderResp{ClientID: "fixture-client"})
			return
		}
		exchanges.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	s.deps.OAuthClient = func(context.Context) (ev1.Client, error) {
		return ev1.Client{HTTP: httpapi.NewClient(server.URL, "")}, nil
	}
}
