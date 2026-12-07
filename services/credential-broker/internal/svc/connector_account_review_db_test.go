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

const accountRollbackProof = "adr.credential-intake.first-account-rollback"

func TestRejectFirstAccountDiscardsItsVersionAndKeepsOtherAccount(t *testing.T) {
	t.Parallel()
	testkit.Req(t, accountRollbackProof)
	s := connectorFormTestBroker(t)
	ctx := t.Context()
	keep := cv1.ConnectorBinding{Request: "request-account-keep", Owner: "alice", Space: "space-a", Recipe: "recipe", Fields: "api_key"}
	newBinding := keep
	newBinding.Request = "request-account-reject"
	keepSecret := rand.Text()
	publishFirstAccount(t, s, keep, keepSecret, "existing-provider-user")
	checked := publishFirstAccount(t, s, newBinding, rand.Text(), "different-provider-user")
	req := cv1.RejectConnectorAccountReq{Request: newBinding.Request, Owner: newBinding.Owner, Space: newBinding.Space,
		Principal: connectorTestPrincipal, Review: checked.ID}
	foreign := req
	foreign.Principal = "cp-00000000000000000000000000000002"
	_, err := rejectConnectorAccount(ctx, s, foreign)
	testkit.Deny(t, accountRollbackProof, herrors.CodeOf(err) == herrors.CodeForbidden)
	version, err := s.loadConnectorForm(ctx, newBinding.Request)
	if err != nil || version.version.id == "" {
		t.Fatalf("read the verified version: %v", err)
	}
	if _, err := rejectConnectorAccount(ctx, s, req); err != nil {
		t.Fatal(err)
	}
	assertDiscardedAccountVersion(t, s, version.version.id)
	_, err = s.acquireConnector(ctx, cv1.AcquireConnectorReq{Binding: newBinding})
	testkit.Deny(t, accountRollbackProof, herrors.CodeOf(err) == herrors.CodeForbidden)
	lease, err := s.acquireConnector(ctx, cv1.AcquireConnectorReq{Binding: keep})
	if err != nil || lease.Fields["api_key"] != keepSecret {
		t.Fatalf("rejecting the new binding changed the previous account: %v", err)
	}
}

func publishFirstAccount(t *testing.T, s connectorFormOps, b cv1.ConnectorBinding, material, handle string) *cv1.FirstAccountReview {
	t.Helper()
	proof := openConfirmedBrowser(t, s, cv1.OpenConnectorFormReq{Binding: b, Principal: connectorTestPrincipal, ExpiresAt: s.deps.Now().Add(time.Minute).Unix()})
	sealBrokerForm(t, s, &proof, map[string]string{"api_key": material})
	checkFormSubmission(t, s, proof, proof.Ciphertext)
	state, err := s.settleConnectorForm(t.Context(), cv1.SettleConnectorFormReq{
		Binding: b, Outcome: cv1.ConnectorConfirmed, Account: cv1.ProviderAccount(handle), AccountLabel: handle,
	})
	if err != nil || state.AccountReview == nil || state.AccountReview.Label != handle {
		t.Fatalf("verification did not return the provider account for private review: %v", err)
	}
	after, err := s.connectorFormState(t.Context(), b)
	if err != nil || after.AccountReview == nil || *after.AccountReview != *state.AccountReview {
		t.Fatalf("the first account review could not be resumed: %v", err)
	}
	return after.AccountReview
}

func assertDiscardedAccountVersion(t *testing.T, s connectorFormOps, version string) {
	t.Helper()
	var state string
	var erased bool
	err := s.db.QueryRowContext(t.Context(), `SELECT m.state, v.material IS NULL AND a.active_version IS NULL
		FROM connector_versions v JOIN connector_accounts a ON a.id=v.account
		JOIN fsm_machines m ON m.kind='credential-version' AND m.id=v.id WHERE v.id=?1`, version).Scan(&state, &erased)
	if err != nil || state != "discarded" || !erased {
		t.Fatalf("the rejected version retained published material: %s %t %v", state, erased, err)
	}
}
