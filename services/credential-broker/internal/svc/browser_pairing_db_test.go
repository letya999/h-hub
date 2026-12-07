//go:build hhubdb && libsqlite3

package svc

import (
	"crypto/rand"
	"slices"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

const connectorTestPrincipal = "cp-00000000000000000000000000000001"

func TestKeyringRecoveryDiscardsPendingBrowserCandidate(t *testing.T) {
	t.Parallel()
	s := connectorFormTestBroker(t)
	ctx := t.Context()
	b := cv1.ConnectorBinding{Request: "req-restore-browser", Owner: "alice", Space: "space-a", Recipe: "fixture", Fields: "token"}
	form := cv1.OpenConnectorFormReq{Binding: b, Principal: connectorTestPrincipal, ExpiresAt: s.deps.Now().Add(time.Minute).Unix()}
	proof, decision := startBrowserComparison(t, s, form)
	requests, err := recoveryRequests(ctx, s.db)
	if err != nil || !slices.Contains(requests, b.Request) {
		t.Fatalf("recovery omitted the unfinished browser request: %v", err)
	}
	if err := applyRecoveryDispositions(ctx, s.Server, map[string]string{b.Request: "reauthorize"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.decideConnectorBrowser(ctx, decision); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("recovery retained a pending chat decision: %v", err)
	}
	if _, err := s.connectorFormView(ctx, proof); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("recovery retained the old browser session: %v", err)
	}
}

func TestPublicBrowserNeedsMatchingPrivateChatDecision(t *testing.T) {
	t.Parallel()
	const invariant = "adr.ingress-ownership.paired-form"
	testkit.Req(t, invariant)
	s := connectorFormTestBroker(t)
	ctx := t.Context()
	b := cv1.ConnectorBinding{Request: "req-browser-decision", Owner: "alice", Space: "space-a", Recipe: "recipe", Fields: "api_key"}
	form := cv1.OpenConnectorFormReq{Binding: b, Principal: connectorTestPrincipal, ExpiresAt: s.deps.Now().Add(time.Minute).Unix()}
	proof, approved := startBrowserComparison(t, s, form)
	foreign := approved
	foreign.Principal = "cp-00000000000000000000000000000002"
	_, err := s.decideConnectorBrowser(ctx, foreign)
	testkit.Deny(t, invariant, herrors.CodeOf(err) == herrors.CodeForbidden)
	foreign = approved
	foreign.Space += "-foreign"
	_, err = s.decideConnectorBrowser(ctx, foreign)
	testkit.Deny(t, invariant, herrors.CodeOf(err) == herrors.CodeForbidden)
	foreign = approved
	foreign.Confirm = false
	if state, err := s.decideConnectorBrowser(ctx, foreign); err != nil || state.State != "pair-blocked" {
		t.Fatalf("chat denial did not block the candidate: %+v %v", state, err)
	}
	_, err = s.connectorFormView(ctx, proof)
	testkit.Deny(t, invariant, herrors.CodeOf(err) == herrors.CodeForbidden)
	_, err = s.decideConnectorBrowser(ctx, approved)
	testkit.Deny(t, invariant, herrors.CodeOf(err) == herrors.CodeForbidden)
}

func startBrowserComparison(t *testing.T, s connectorFormOps, form cv1.OpenConnectorFormReq) (cv1.SubmitConnectorFormReq, cv1.BrowserPairDecision) {
	t.Helper()
	ctx := t.Context()
	open, err := s.openConnectorForm(ctx, form)
	if err != nil || open.State != "unpaired" || open.BrowserTicket != "" {
		t.Fatalf("public form did not require chat confirmation: %s %v", open.State, err)
	}
	b := form.Binding
	proof := cv1.SubmitConnectorFormReq{Request: b.Request, BrowserSession: rand.Text(), BeginBrowser: true}
	out, err := s.connectorFormView(ctx, proof)
	if err != nil || out.Snapshot.State != "pairing" || len(out.PublicKey)+len(out.Fields) != 0 || out.PairingCode == "" {
		t.Fatalf("public form did not limit pre-confirmation data: %s %v", out.Snapshot.State, err)
	}
	proof.BeginBrowser, proof.StatusOnly = false, true
	state, err := s.connectorFormState(ctx, b)
	if err != nil || state.Pairing == nil || state.Pairing.Code() != out.PairingCode {
		t.Fatalf("chat and browser received different comparison codes: %v", err)
	}
	return proof, cv1.BrowserPairDecision{Request: b.Request, Owner: b.Owner, Space: b.Space, Principal: form.Principal, Pairing: *state.Pairing, Confirm: true}
}

func openConfirmedBrowser(t *testing.T, s connectorFormOps, form cv1.OpenConnectorFormReq) cv1.SubmitConnectorFormReq {
	t.Helper()
	proof, decision := startBrowserComparison(t, s, form)
	if state, err := s.decideConnectorBrowser(t.Context(), decision); err != nil || state.State != "open" {
		t.Fatalf("chat confirmation did not open the form: %s %v", state.State, err)
	}
	proof.StatusOnly = false
	return proof
}
