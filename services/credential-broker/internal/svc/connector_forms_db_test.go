//go:build hhubdb && libsqlite3

package svc

import (
	"context"
	"crypto/rand"
	"path/filepath"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/seal"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestConnectorCredentialFormScopeAndReplay(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.verified-secret-form.single-use-binding")
	ctx := t.Context()
	s := connectorFormTestBroker(t)
	now := s.deps.Now()
	b := cv1.ConnectorBinding{Request: "req-connector-demo", Owner: "alice", Space: "space-a", Recipe: "recipe", Scope: "example/private"}
	form, err := s.openConnectorForm(ctx, cv1.OpenConnectorFormReq{Binding: b, Loopback: true, ExpiresAt: now.Add(time.Minute).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	token := "fixture_" + rand.Text()
	for _, wrong := range []string{"", rand.Text()} {
		_, err := s.submitConnectorForm(ctx, cv1.SubmitConnectorFormReq{Request: b.Request, BrowserTicket: wrong, Loopback: true})
		testkit.Deny(t, "adr.verified-secret-form.single-use-binding", herrors.CodeOf(err) == herrors.CodeForbidden)
	}
	submit := cv1.SubmitConnectorFormReq{Request: b.Request, BrowserTicket: form.BrowserTicket, Loopback: true}
	sealBrokerForm(t, s, &submit, map[string]string{"value": token})
	if res, err := s.submitConnectorForm(ctx, submit); err != nil || res.State != "pending" {
		t.Fatalf("form state %s: %v", res.State, err)
	}
	submit.Ciphertext = []byte("replacement_" + rand.Text())
	if res, err := s.submitConnectorForm(ctx, submit); err != nil || res.State != "pending" {
		t.Fatalf("replay state %s: %v", res.State, err)
	}
	res, err := s.acquireConnector(ctx, cv1.AcquireConnectorReq{Binding: b, Verify: true})
	if err != nil || res.Fields["value"] != token {
		t.Fatalf("verification lease failed or replay changed its value: %v", err)
	}
	assertActivatedCredentialScope(t, s, b, token, submit)
}

func TestProtectedOriginIntakeWritesOnlyTheReviewedHost(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := connectorFormTestBroker(t)
	b := cv1.ConnectorBinding{Request: "req-connector-origin", Owner: "alice", Space: "space-a",
		Recipe: "recipe", Fields: cv1.FormOriginField}
	definition := cv1.FormDefinition{CollectOrigin: true, OriginSuffix: ".example.com", Fields: []cv1.FormField{
		{ID: cv1.FormOriginField, Kind: "text", Max: 1024, Required: true, Label: cv1.CredentialFieldLabel(cv1.FormOriginField)},
	}}
	form, err := s.openConnectorForm(ctx, cv1.OpenConnectorFormReq{Binding: b, Definition: definition,
		Loopback: true, ExpiresAt: s.deps.Now().Add(time.Minute).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	input := cv1.SubmitConnectorFormReq{Request: b.Request, BrowserTicket: form.BrowserTicket, Loopback: true}
	for _, denied := range []string{"https://10.2.3.4", "https://other.example.net"} {
		sealBrokerForm(t, s, &input, map[string]string{cv1.FormOriginField: denied})
		if _, err := s.submitConnectorForm(ctx, input); herrors.CodeOf(err) != herrors.CodeInvalid {
			t.Fatalf("unapproved origin was accepted: %v", err)
		}
	}
	sealBrokerForm(t, s, &input, map[string]string{cv1.FormOriginField: "https://Company.example.com/"})
	if _, err := s.submitConnectorForm(ctx, input); err != nil {
		t.Fatal(err)
	}
	got, err := s.connectorFormState(ctx, b)
	if err != nil || got.SetupOrigin != "https://company.example.com" {
		t.Fatalf("origin receipt %+v, %v", got, err)
	}
	if _, err := s.acquireConnector(ctx, cv1.AcquireConnectorReq{Binding: b, Verify: true}); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("origin-only form was given a credential lease: %v", err)
	}
}

func assertVerifiedFormReceipt(t *testing.T, s connectorFormOps, submit cv1.SubmitConnectorFormReq) {
	t.Helper()
	submit.Ciphertext, submit.StatusOnly = nil, true
	if view, err := s.connectorFormView(t.Context(), submit); err != nil || view.Snapshot.State != "ready" || len(view.PublicKey) != 0 {
		t.Fatalf("paired browser could not resume verified status: %s %v", view.Snapshot.State, err)
	}
	var intake bool
	if err := s.db.QueryRowContext(t.Context(), "SELECT EXISTS(SELECT 1 FROM connector_intake WHERE request=?1)", submit.Request).Scan(&intake); err != nil || intake {
		t.Fatalf("verified form retained transient intake: %v", err)
	}
	submit.BrowserTicket = rand.Text()
	if _, err := s.connectorFormView(t.Context(), submit); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("unpaired browser read a verified receipt: %v", err)
	}
}

func TestLoopbackConnectorFormRequiresApprovalTicket(t *testing.T) {
	t.Parallel()
	s := connectorFormTestBroker(t)
	b := cv1.ConnectorBinding{Request: "req-loopback-demo", Owner: "alice", Space: "space-a", Recipe: "recipe", Scope: "example/private"}
	open := cv1.OpenConnectorFormReq{Binding: b, Principal: connectorTestPrincipal, Loopback: true,
		ExpiresAt: s.deps.Now().Add(time.Minute).Unix()}
	form, err := s.openConnectorForm(t.Context(), open)
	if err != nil || form.BrowserTicket == "" {
		t.Fatalf("open loopback form: %v", err)
	}
	open.ExpiresAt += 30
	replay, err := s.openConnectorForm(t.Context(), open)
	if err != nil || replay != form || replay.ExpiresAt == open.ExpiresAt {
		t.Fatalf("repeat loopback delivery changed the ticket or initial deadline: %v", err)
	}
	in := cv1.SubmitConnectorFormReq{Request: b.Request, Loopback: true}
	if _, err := s.submitConnectorForm(t.Context(), in); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatal("form identifier authorized a submission without the browser ticket")
	}
	in.BrowserTicket = form.BrowserTicket
	sealBrokerForm(t, s, &in, map[string]string{"value": rand.Text()})
	if res, err := s.submitConnectorForm(t.Context(), in); err != nil || res.State != "pending" {
		t.Fatalf("submit loopback form: %s %v", res.State, err)
	}
}

func TestConnectorDeletionClosesUndeliveredForm(t *testing.T) {
	t.Parallel()
	s := connectorFormTestBroker(t)
	ctx := t.Context()
	b := cv1.ConnectorBinding{Request: "req-never-delivered", Owner: "alice", Space: "space-a", Recipe: "recipe", Scope: "example/private"}
	if _, err := s.forgetConnectorCredential(ctx, b); err != nil {
		t.Fatal(err)
	}
	open := cv1.OpenConnectorFormReq{Binding: b, Principal: connectorTestPrincipal, Loopback: true,
		ExpiresAt: s.deps.Now().Add(time.Minute).Unix()}
	if form, err := s.openConnectorForm(ctx, open); herrors.CodeOf(err) != herrors.CodeConflict || form.BrowserTicket != "" {
		t.Fatalf("late form delivery opened a deleted request: %v", err)
	}
}

func TestPrivateMockFormRequiresBoundBrowserTicket(t *testing.T) {
	t.Parallel()
	const invariant = "adr.mock-credential-form.private-origin"
	testkit.Req(t, invariant)
	s := connectorFormTestBroker(t)
	b := cv1.ConnectorBinding{Request: "req-mock-ticket-proof", Owner: "alice", Space: "space-a", Recipe: "recipe", Fields: "api_key"}
	open := cv1.OpenConnectorFormReq{Binding: b, ExpiresAt: s.deps.Now().Add(time.Minute).Unix()}
	if _, err := s.openConnectorForm(t.Context(), open); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("public form accepted without Telegram identity: %v", err)
	}
	open.Loopback = true
	form, err := s.openConnectorForm(t.Context(), open)
	if err != nil || form.BrowserTicket == "" {
		t.Fatalf("mock did not receive an approval-bound ticket: %v", err)
	}
	foreign := open
	foreign.Binding.Request, foreign.Binding.Owner, foreign.Binding.Space = "req-foreign-mock-ticket", "bob", "space-b"
	other, err := s.openConnectorForm(t.Context(), foreign)
	if err != nil || other.BrowserTicket == "" {
		t.Fatalf("second owner did not receive a paired mock ticket: %v", err)
	}
	input := cv1.SubmitConnectorFormReq{Request: b.Request, BrowserTicket: other.BrowserTicket, Loopback: true}
	_, err = s.submitConnectorForm(t.Context(), input)
	testkit.Deny(t, invariant, herrors.CodeOf(err) == herrors.CodeForbidden)
	input.BrowserTicket = form.BrowserTicket
	sealBrokerForm(t, s, &input, map[string]string{"api_key": rand.Text()})
	if result, err := s.submitConnectorForm(t.Context(), input); err != nil || result.State != "pending" {
		t.Fatalf("the approved mock ticket did not stage the credential: %s %v", result.State, err)
	}
}

func TestConnectorFormUsesDeclaredFields(t *testing.T) {
	t.Parallel()
	s := connectorFormTestBroker(t)
	ctx := t.Context()
	b := cv1.ConnectorBinding{Request: "req-two-field-form", Owner: "alice", Space: "space-a", Recipe: "recipe", Fields: "client_id,key"}
	form, err := s.openConnectorForm(ctx, cv1.OpenConnectorFormReq{Binding: b, Principal: connectorTestPrincipal, Loopback: true,
		ExpiresAt: s.deps.Now().Add(time.Minute).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	in := cv1.SubmitConnectorFormReq{Request: b.Request, BrowserTicket: form.BrowserTicket, Loopback: true}
	sealBrokerForm(t, s, &in, map[string]string{"injected": "extra", "key": "fixture-key"})
	if _, err := s.submitConnectorForm(ctx, in); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("undeclared field was accepted: %v", err)
	}
	sealBrokerForm(t, s, &in, map[string]string{"client_id": "fixture-id", "key": "fixture-key"})
	if state, err := s.submitConnectorForm(ctx, in); err != nil || state.State != "pending" {
		t.Fatalf("declared fields were refused: %v", err)
	}
	res, err := s.acquireConnector(ctx, cv1.AcquireConnectorReq{Binding: b, Verify: true})
	if err != nil || res.Fields["client_id"] != "fixture-id" || res.Fields["key"] != "fixture-key" {
		t.Fatalf("probe did not receive the declared fields: %v", err)
	}
}

func TestCredentialEnvelopeBindsPairingSchemaAndDeadline(t *testing.T) {
	t.Parallel()
	const schema = "adr.credential-intake.paired-schema"
	const pairing = "adr.ingress-ownership.paired-form"
	const presentation = "adr.credential-form-text.reviewed-presentation"
	testkit.Req(t, schema, pairing, presentation)
	s := connectorFormTestBroker(t)
	ctx, now := t.Context(), s.deps.Now()
	s.deps.Now = func() time.Time { return now }
	b := cv1.ConnectorBinding{Request: "req-public-envelope", Owner: "alice", Space: "a", Recipe: "source", Fields: "api_key"}
	open := cv1.OpenConnectorFormReq{Binding: b, Principal: connectorTestPrincipal, ExpiresAt: now.Add(time.Minute).Unix()}
	in := openConfirmedBrowser(t, s, open)
	view, err := s.connectorFormView(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	in.Loopback = true
	_, err = s.connectorFormView(ctx, in)
	testkit.Deny(t, pairing, herrors.CodeOf(err) == herrors.CodeForbidden)
	in.Loopback = false
	values := map[string]string{"api_key": rand.Text()}
	changed := view.FormDefinition
	changed.Fields[0].Label.RU = "Ключ другого получателя"
	aad, err := cv1.FormAttemptContext(b, open.Plan, changed, view.Snapshot.Revision)
	if err != nil {
		t.Fatal(err)
	}
	in.Ciphertext = testkit.SealForm(t, view.PublicKey, aad, cv1.FormKeyContext, values)
	_, err = s.submitConnectorForm(ctx, in)
	testkit.Deny(t, presentation, herrors.CodeOf(err) == herrors.CodeForbidden)
	in.Ciphertext = testkit.SealForm(t, view.PublicKey, view.Context, cv1.FormKeyContext, values)
	now = now.Add(time.Minute)
	_, err = s.submitConnectorForm(ctx, in)
	testkit.Deny(t, schema, herrors.CodeOf(err) == herrors.CodeForbidden)
	now = now.Add(-time.Minute)
	if state, err := s.submitConnectorForm(ctx, in); err != nil || state.State != "pending" {
		t.Fatalf("a refused submission consumed the original form: %s %v", state.State, err)
	}
}

func assertActivatedCredentialScope(t *testing.T, s connectorFormOps, b cv1.ConnectorBinding, token string, submit cv1.SubmitConnectorFormReq) {
	t.Helper()
	ctx := t.Context()
	if _, err := s.acquireConnector(ctx, cv1.AcquireConnectorReq{Binding: b}); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatal("pending credential was usable before provider verification")
	}
	if state, err := s.settleConnectorForm(ctx, cv1.SettleConnectorFormReq{Binding: b, Outcome: cv1.ConnectorConfirmed}); err != nil || state.State != "ready" {
		t.Fatalf("activate credential: %s %v", state.State, err)
	}
	assertVerifiedFormReceipt(t, s, submit)
	other := b
	other.Space = "space-b"
	if _, err := s.acquireConnector(ctx, cv1.AcquireConnectorReq{Binding: other}); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatal("foreign space acquired the token")
	}
	if res, err := s.acquireConnector(ctx, cv1.AcquireConnectorReq{Binding: b}); err != nil || res.Fields["value"] != token {
		t.Fatalf("active credential lease failed: %v", err)
	}
	if _, err := s.forgetConnectorCredential(ctx, b); err != nil {
		t.Fatal(err)
	}
	if _, err := s.acquireConnector(ctx, cv1.AcquireConnectorReq{Binding: b}); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatal("forgotten credential could still be acquired")
	}
}

const connectorFormTestKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func connectorFormTestBroker(t *testing.T) connectorFormOps {
	t.Helper()
	path := filepath.Join(t.TempDir(), "broker.db")
	db, err := Open(t.Context(), path, connectorFormTestKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	sealer, err := seal.New(make([]byte, seal.KeyLen))
	if err != nil {
		t.Fatal(err)
	}
	return connectorFormOps{New("credential-broker", db, Deps{Sealer: sealer, Now: time.Now, DBPath: path, CheckGrant: allowTestConnectorGrant}, nil)}
}

func allowTestConnectorGrant(context.Context, sv1.CheckGrantReq) (sv1.CheckGrantResp, error) {
	return sv1.CheckGrantResp{Passport: "fixture-passport"}, nil
}

func sealBrokerForm(t *testing.T, s connectorFormOps, in *cv1.SubmitConnectorFormReq, fields map[string]string) {
	t.Helper()
	proof := *in
	proof.Ciphertext = nil
	view, err := s.connectorFormView(t.Context(), proof)
	if err != nil {
		t.Fatal(err)
	}
	in.Ciphertext = testkit.SealForm(t, view.PublicKey, view.Context, cv1.FormKeyContext, fields)
}
