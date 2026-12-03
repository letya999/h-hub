//go:build hhubdb && libsqlite3

package svc

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/url"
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
	key, signer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := s.deps.Now()
	b := cv1.ConnectorBinding{Request: "req-connector-demo", Owner: "alice", Space: "space-a", Recipe: "recipe", Scope: "example/private"}
	if _, err := s.openConnectorForm(ctx, cv1.OpenConnectorFormReq{Binding: b,
		UserID: 42, BotID: 73, ExpiresAt: now.Add(time.Minute).Unix()}); err != nil {
		t.Fatal(err)
	}
	token := "fixture_" + rand.Text()
	for _, wrong := range []string{
		telegramFormTestData(signer, 17, 73, now),
		telegramFormTestData(signer, 42, 18, now),
		telegramFormTestData(signer, 42, 73, now.Add(-6*time.Minute)),
	} {
		_, err := s.submitTelegramForm(ctx, cv1.SubmitConnectorFormReq{Request: b.Request, InitData: wrong, Value: token}, key)
		testkit.Deny(t, "adr.verified-secret-form.single-use-binding", herrors.CodeOf(err) == herrors.CodeForbidden)
	}
	submit := cv1.SubmitConnectorFormReq{Request: b.Request, InitData: telegramFormTestData(signer, 42, 73, now), Value: token}
	if res, err := s.submitTelegramForm(ctx, submit, key); err != nil || res.State != "pending" {
		t.Fatalf("form state %s: %v", res.State, err)
	}
	submit.Value = "replacement_" + rand.Text()
	if res, err := s.submitTelegramForm(ctx, submit, key); err != nil || res.State != "pending" {
		t.Fatalf("replay state %s: %v", res.State, err)
	}
	res, err := s.acquireConnector(ctx, cv1.AcquireConnectorReq{Binding: b, Verify: true})
	if err != nil || res.Fields["value"] != token {
		t.Fatalf("verification lease failed or replay changed its value: %v", err)
	}
	assertActivatedCredentialScope(t, s, b, token)
}

func TestLoopbackConnectorFormRequiresApprovalTicket(t *testing.T) {
	t.Parallel()
	s := connectorFormTestBroker(t)
	b := cv1.ConnectorBinding{Request: "req-loopback-demo", Owner: "alice", Space: "space-a", Recipe: "recipe", Scope: "example/private"}
	open := cv1.OpenConnectorFormReq{Binding: b, UserID: 42, BotID: 73, Loopback: true,
		ExpiresAt: s.deps.Now().Add(time.Minute).Unix()}
	form, err := s.openConnectorForm(t.Context(), open)
	if err != nil || form.BrowserTicket == "" {
		t.Fatalf("open loopback form: %v", err)
	}
	replay, err := s.openConnectorForm(t.Context(), open)
	if err != nil || replay.BrowserTicket != form.BrowserTicket {
		t.Fatalf("repeat loopback delivery changed the ticket: %v", err)
	}
	in := cv1.SubmitConnectorFormReq{Request: b.Request, Value: "fixture_" + rand.Text()}
	if _, err := s.submitConnectorForm(t.Context(), in); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatal("form identifier authorized a submission without the browser ticket")
	}
	in.BrowserTicket = form.BrowserTicket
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
	open := cv1.OpenConnectorFormReq{Binding: b, UserID: 42, BotID: 73, Loopback: true,
		ExpiresAt: s.deps.Now().Add(time.Minute).Unix()}
	if form, err := s.openConnectorForm(ctx, open); herrors.CodeOf(err) != herrors.CodeConflict || form.BrowserTicket != "" {
		t.Fatalf("late form delivery opened a deleted request: %v", err)
	}
}

func TestPrivateMockFormRequiresBoundBrowserTicket(t *testing.T) {
	t.Parallel()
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
	input := cv1.SubmitConnectorFormReq{Request: b.Request, BrowserTicket: "wrong-ticket", Fields: map[string]string{"api_key": "fixture_" + rand.Text()}}
	if _, err := s.submitConnectorForm(t.Context(), input); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("wrong mock ticket was accepted: %v", err)
	}
	input.BrowserTicket = form.BrowserTicket
	if result, err := s.submitConnectorForm(t.Context(), input); err != nil || result.State != "pending" {
		t.Fatalf("the approved mock ticket did not stage the credential: %s %v", result.State, err)
	}
}

func TestConnectorFormUsesDeclaredFields(t *testing.T) {
	t.Parallel()
	s := connectorFormTestBroker(t)
	ctx := t.Context()
	b := cv1.ConnectorBinding{Request: "req-two-field-form", Owner: "alice", Space: "space-a", Recipe: "recipe", Fields: "client_id,key"}
	form, err := s.openConnectorForm(ctx, cv1.OpenConnectorFormReq{Binding: b, UserID: 42, BotID: 73, Loopback: true,
		ExpiresAt: s.deps.Now().Add(time.Minute).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	in := cv1.SubmitConnectorFormReq{Request: b.Request, BrowserTicket: form.BrowserTicket,
		Fields: map[string]string{"injected": "extra", "key": "fixture-key"}}
	if _, err := s.submitConnectorForm(ctx, in); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("undeclared field was accepted: %v", err)
	}
	in.Fields = map[string]string{"client_id": "fixture-id", "key": "fixture-key"}
	if state, err := s.submitConnectorForm(ctx, in); err != nil || state.State != "pending" {
		t.Fatalf("declared fields were refused: %v", err)
	}
	res, err := s.acquireConnector(ctx, cv1.AcquireConnectorReq{Binding: b, Verify: true})
	if err != nil || res.Fields["client_id"] != in.Fields["client_id"] || res.Fields["key"] != in.Fields["key"] {
		t.Fatalf("probe did not receive the declared fields: %v", err)
	}
}

func assertActivatedCredentialScope(t *testing.T, s connectorFormOps, b cv1.ConnectorBinding, token string) {
	t.Helper()
	ctx := t.Context()
	if _, err := s.acquireConnector(ctx, cv1.AcquireConnectorReq{Binding: b}); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatal("pending credential was usable before provider verification")
	}
	if state, err := s.settleConnectorForm(ctx, cv1.SettleConnectorFormReq{Binding: b, Verified: true}); err != nil || state.State != "ready" {
		t.Fatalf("activate credential: %s %v", state.State, err)
	}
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

func telegramFormTestData(signer ed25519.PrivateKey, user, bot int64, now time.Time) string {
	date := fmt.Sprint(now.Unix())
	identity := fmt.Sprintf(`{"id":%d}`, user)
	data := []byte(fmt.Sprintf("%d:WebAppData\nauth_date=%s\nuser=%s", bot, date, identity))
	signature := base64.RawURLEncoding.EncodeToString(ed25519.Sign(signer, data))
	return url.Values{"auth_date": {date}, "user": {identity}, "signature": {signature}}.Encode()
}
