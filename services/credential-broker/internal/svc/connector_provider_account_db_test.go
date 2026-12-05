//go:build hhubdb && libsqlite3

package svc

import (
	"database/sql"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/store"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestOIDCSubjectMustMatchReviewedPermissionAccount(t *testing.T) {
	t.Parallel()
	for _, wrong := range []bool{false, true} {
		s := connectorOAuthOps{connectorFormTestBroker(t)}
		profile := cv1.OAuthProfile{JWKS: "https://fixture.example/jwks", VerifyPath: "/permission"}
		b := cv1.ConnectorBinding{Request: "request-provider-subject", Owner: "owner", Space: "fixture", Recipe: "remote:oidc@1", Scope: profile.Scope()}
		req := cv1.OpenConnectorFormReq{Binding: b, Loopback: true, ExpiresAt: s.deps.Now().Add(time.Minute).Unix(), OAuth: &profile,
			Callback: "http://localhost:18719" + cv1.ConnectorOAuthCallback, Definition: cv1.FormDefinition{AccountProof: true}}
		if _, err := s.openConnectorForm(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		stageVerifiedOIDCSubject(t, s, b)
		testkit.Req(t, "adr.credential-verdict.typed-result")
		for _, outcome := range []cv1.ConnectorOutcome{"", cv1.ConnectorSucceeded} {
			_, err := s.settleConnectorForm(t.Context(), cv1.SettleConnectorFormReq{Binding: b, Outcome: outcome})
			testkit.Deny(t, "adr.credential-verdict.typed-result", herrors.CodeOf(err) == herrors.CodeInvalid)
		}
		verdict := cv1.SettleConnectorFormReq{Binding: b, Outcome: cv1.ConnectorConfirmed, Account: cv1.ProviderAccount("expected-subject")}
		want := "ready"
		if wrong {
			verdict.Account, want = cv1.ProviderAccount("other-subject"), "rejected"
		}
		if state, err := s.settleConnectorForm(t.Context(), verdict); err != nil || state.State != want {
			t.Fatalf("wrong=%t: got state %q, want %q: %v", wrong, state.State, want, err)
		}
	}
}

func stageVerifiedOIDCSubject(t *testing.T, s connectorOAuthOps, binding cv1.ConnectorBinding) {
	t.Helper()
	f, err := s.loadConnectorForm(t.Context(), binding.Request)
	if err != nil {
		t.Fatal(err)
	}
	material := oauthCredential{Token: cv1.OAuthToken{AccessToken: "synthetic-token", Subject: "expected-subject"}}
	blob, err := s.sealOAuth(connectorSealPurpose, binding.Request, material)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ExecTransaction(t.Context(), s.db, func(tx *sql.Tx) error {
		return submitConnectorFormTx(t.Context(), tx, f, blob, s.deps.Now())
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAuthenticatedTransportProofDoesNotConfirmTheProviderAccount(t *testing.T) {
	t.Parallel()
	s := connectorOAuthOps{connectorFormTestBroker(t)}
	profile := cv1.OAuthProfile{JWKS: "https://fixture.example/jwks", VerifyPath: "/permission"}
	b := cv1.ConnectorBinding{Request: "request-provider-authenticated", Owner: "owner", Space: "fixture", Recipe: "remote:oidc@1", Scope: profile.Scope()}
	req := cv1.OpenConnectorFormReq{Binding: b, Loopback: true, ExpiresAt: s.deps.Now().Add(time.Minute).Unix(), OAuth: &profile,
		Callback: "http://localhost:18719" + cv1.ConnectorOAuthCallback, Definition: cv1.FormDefinition{AccountProof: true}}
	if _, err := s.openConnectorForm(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	stageVerifiedOIDCSubject(t, s, b)
	state, err := s.settleConnectorForm(t.Context(), cv1.SettleConnectorFormReq{Binding: b, Outcome: cv1.ConnectorAuthenticated})
	testkit.Deny(t, "adr.verification-ladder.graded-proof", err == nil && state.State == "rejected")
}
