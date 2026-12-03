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
	open, err := s.openConnectorForm(ctx, cv1.OpenConnectorFormReq{Binding: b, UserID: 42, ExpiresAt: s.deps.Now().Add(time.Minute).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	proof := cv1.SubmitConnectorFormReq{Request: b.Request, BrowserTicket: open.BrowserTicket, BrowserSession: rand.Text()}
	view, err := s.connectorFormView(ctx, proof)
	if err != nil {
		t.Fatal(err)
	}
	proof.BrowserTicket = ""
	cipher := testkit.SealForm(t, view.PublicKey, view.Context, cv1.FormKeyContext, map[string]string{"api_key": rand.Text()})
	checkFormSubmission(t, s, proof, cipher)
	for range 2 {
		if _, err := endConnectorForm(s, ctx, b, true); err != nil {
			t.Fatal(err)
		}
	}
	_, err = s.connectorFormView(ctx, proof)
	testkit.Deny(t, "adr.credential-intake.attempt-revision", herrors.CodeOf(err) == herrors.CodeForbidden)
	proof.Ciphertext = cipher
	_, err = s.submitConnectorForm(ctx, proof)
	testkit.Deny(t, "adr.credential-intake.attempt-revision", herrors.CodeOf(err) == herrors.CodeForbidden)
	if state, err := s.settleConnectorForm(ctx, cv1.SettleConnectorFormReq{Binding: b, Verified: true}); err != nil || state.State != "rejected" {
		t.Fatalf("late success changed retired form: %s %v", state.State, err)
	}
}
