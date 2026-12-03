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

func TestConnectorCorrectionRetainsOnlyVerifiedAttemptFields(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.credential-intake.attempt-revision")
	s := connectorFormTestBroker(t)
	b := cv1.ConnectorBinding{Request: "req-correction-test", Owner: "alice", Space: "space", Recipe: "source", Fields: "token,workspace"}
	def := cv1.FormDefinition{Fields: []cv1.FormField{
		{ID: "token", Kind: "text", Required: true, Sensitive: true, Max: 100, LabelKey: "form.credential.field"},
		{ID: "workspace", Kind: "text", Mode: "probe", SourceRule: "required", Max: 100, LabelKey: "form.credential.field"},
	}}
	ctx := t.Context()
	open, err := s.openConnectorForm(ctx, cv1.OpenConnectorFormReq{Binding: b, UserID: 42,
		ExpiresAt: s.deps.Now().Add(time.Minute).Unix(), Definition: def})
	if err != nil {
		t.Fatal(err)
	}
	proof := cv1.SubmitConnectorFormReq{Request: b.Request, BrowserTicket: open.BrowserTicket, BrowserSession: rand.Text()}
	view, err := s.connectorFormView(ctx, proof)
	if err != nil {
		t.Fatal(err)
	}
	other := proof
	other.BrowserSession = rand.Text()
	if _, err := s.connectorFormView(ctx, other); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatal("a second browser paired with the spent ticket")
	}
	proof.BrowserTicket = ""
	value := rand.Text()
	cipher := testkit.SealForm(t, view.PublicKey, view.Context, cv1.FormKeyContext, map[string]any{
		"Values": map[string]string{"token": value}, "Skipped": []string{"workspace"},
	})
	checkFormSubmission(t, s, proof, cipher)
	verify := cv1.SettleConnectorFormReq{Binding: b, Outcome: "needs-field", Field: "workspace"}
	if state, err := s.settleConnectorForm(ctx, verify); err != nil || state.Revision != 1 || state.State != "open" {
		t.Fatalf("known field did not reopen the attempt: %+v %v", state, err)
	}
	checkFormCorrection(t, s, proof, verify, value, cipher)
}

func checkFormSubmission(t *testing.T, s connectorFormOps, proof cv1.SubmitConnectorFormReq, cipher []byte) {
	t.Helper()
	proof.Ciphertext = cipher
	if state, err := s.submitConnectorForm(t.Context(), proof); err != nil || state.State != "pending" {
		t.Fatalf("expected a staged attempt: %+v %v", state, err)
	}
}

func checkFormCorrection(t *testing.T, s connectorFormOps, proof cv1.SubmitConnectorFormReq, verify cv1.SettleConnectorFormReq,
	value string, old []byte) {
	t.Helper()
	ctx := t.Context()
	view, err := s.connectorFormView(ctx, proof)
	if err != nil || view.Snapshot.Needed != "workspace" || !slices.Equal(view.Snapshot.Received, []string{"token"}) {
		t.Fatalf("correction did not restore safe field status: %+v %v", view.Snapshot, err)
	}
	proof.Ciphertext = old
	_, err = s.submitConnectorForm(ctx, proof)
	testkit.Deny(t, "adr.credential-intake.attempt-revision", herrors.CodeOf(err) == herrors.CodeConflict)
	proof.Revision = view.Snapshot.Revision
	cipher := testkit.SealForm(t, view.PublicKey, view.Context, cv1.FormKeyContext, map[string]any{
		"Values": map[string]string{"workspace": "tenant-42"},
	})
	checkFormSubmission(t, s, proof, cipher)
	binding := verify.Binding
	if state, err := s.settleConnectorForm(ctx, cv1.SettleConnectorFormReq{Binding: binding, Verified: true}); err != nil || state.State != "pending" {
		t.Fatalf("stale verification published new values: %+v %v", state, err)
	}
	res, err := s.acquireConnector(ctx, cv1.AcquireConnectorReq{Binding: binding, Verify: true})
	if err != nil || res.Fields["token"] != value || res.Fields["workspace"] != "tenant-42" {
		t.Fatalf("verification could not acquire the corrected version: %v", err)
	}
}
