//go:build hhubdb && libsqlite3

package svc

import (
	"crypto/rand"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestRetiredFormImmediatelyRefusesPairedBrowser(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.credential-intake.attempt-revision")
	s := connectorFormTestBroker(t)
	ctx := t.Context()
	b := cv1.ConnectorBinding{Request: "request-retired-browser", Owner: "owner", Space: "space", Recipe: "fixture", Fields: "api_key"}
	proof := openConfirmedBrowser(t, s, cv1.OpenConnectorFormReq{Binding: b, Principal: connectorTestPrincipal, ExpiresAt: s.deps.Now().Add(time.Minute).Unix()})
	view, err := s.connectorFormView(ctx, proof)
	if err != nil {
		t.Fatal(err)
	}
	cipher := testkit.SealForm(t, view.PublicKey, view.Context, cv1.FormKeyContext, map[string]string{"api_key": rand.Text()})
	checkFormSubmission(t, s, proof, cipher)
	for range 2 {
		if _, err := s.forgetConnectorCredential(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	_, err = s.connectorFormView(ctx, proof)
	testkit.Deny(t, "adr.credential-intake.attempt-revision", herrors.CodeOf(err) == herrors.CodeForbidden)
	proof.Ciphertext = cipher
	_, err = s.submitConnectorForm(ctx, proof)
	testkit.Deny(t, "adr.credential-intake.attempt-revision", herrors.CodeOf(err) == herrors.CodeForbidden)
	if state, err := s.settleConnectorForm(ctx, cv1.SettleConnectorFormReq{Binding: b, Outcome: cv1.ConnectorConfirmed}); err != nil || state.State != "rejected" {
		t.Fatalf("late success changed retired form: %s %v", state.State, err)
	}
}

func TestBrowserPairingBlocksAndRequiresFreshFormAfterTwelveFailures(t *testing.T) {
	t.Parallel()
	s := connectorFormTestBroker(t)
	ctx := t.Context()
	b := cv1.ConnectorBinding{Request: "request-blocked-browser", Owner: "owner", Space: "space", Recipe: "fixture", Fields: "api_key"}
	form := cv1.OpenConnectorFormReq{Binding: b, Principal: connectorTestPrincipal, ExpiresAt: s.deps.Now().Add(time.Minute).Unix()}
	proof, decision := startBrowserComparison(t, s, form)
	foreign := cv1.SubmitConnectorFormReq{Request: b.Request, BeginBrowser: true, BrowserSession: rand.Text()}
	for range 13 {
		if _, err := s.connectorFormView(ctx, foreign); herrors.CodeOf(err) != herrors.CodeForbidden {
			t.Fatalf("different browser was not refused: %v", err)
		}
	}
	current, err := s.loadConnectorForm(ctx, b.Request)
	if err != nil || current.pairFailures != 12 || current.state != "pair-blocked" {
		t.Fatalf("pairing limit was not retained: %d %v", current.pairFailures, err)
	}
	if _, err := s.decideConnectorBrowser(ctx, decision); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("blocked request accepted chat confirmation: %v", err)
	}
	if _, err := s.connectorFormView(ctx, proof); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("blocked request accepted the original browser: %v", err)
	}
	if _, err := s.forgetConnectorCredential(ctx, b); err != nil {
		t.Fatal(err)
	}
	form.Binding.Request = "request-reissued-browser"
	next := openConfirmedBrowser(t, s, form)
	if view, err := s.connectorFormView(ctx, next); err != nil || len(view.PublicKey) == 0 {
		t.Fatalf("the replacement did not admit its browser: %v", err)
	}
	if _, err := s.connectorFormView(ctx, proof); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("reissue reopened the retired request: %v", err)
	}
}
