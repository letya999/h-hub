//go:build hhubdb && libsqlite3

package svc

import (
	"crypto/rand"
	"strings"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestReusedConnectorAccountSurvivesOtherBindingRevocation(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-credential-accounts.independent-binding")
	s := connectorFormTestBroker(t)
	ctx := t.Context()
	first := cv1.ConnectorBinding{Request: "request-account-first", Owner: "alice", Space: "workspace-a",
		Recipe: "remote:proof@1", Scope: "first-approved-peer", Fields: "api_key"}
	plan := cv1.ConnectorBindingPlan{Target: "primary", Connector: "connector-account-first", Digest: strings.Repeat("a", 64), Requirement: "api",
		Provider: "https://issuer.example", Purpose: strings.Repeat("c", 64), Destination: "https://issuer.example/first",
		Operation: "mcp", Consumer: "egress-gateway", Capabilities: "connectors.use"}
	secret := rand.Text()
	form := openAccountForm(t, s, first, plan)
	sealBrokerForm(t, s, &form, map[string]string{"api_key": secret})
	activateAccountForm(t, s, first, form, cv1.ProviderAccount("verified-owner"))
	firstLease := cv1.AcquireConnectorReq{Binding: first, Destination: plan.Destination, Operation: plan.Operation}
	firstLease.Binding.Pin, firstLease.Binding.Capability = plan.Pin(), "connectors.use"
	if _, err := s.acquireConnector(ctx, firstLease); err != nil {
		t.Fatalf("original binding could not acquire its version: %v", err)
	}
	ready, err := s.loadConnectorForm(ctx, first.Request)
	if err != nil || ready.version.account == "" {
		t.Fatalf("read the published account: %v", err)
	}
	ref := cv1.CredentialAccountPrefix + ready.version.account
	checkForeignAccountRejected(t, s, first, plan, ref)
	second := first
	second.Request, second.Recipe, second.Scope = "request-account-second", "remote:alternate@1", "second-approved-peer"
	plan.Connector, plan.Target, plan.Digest, plan.Destination = "connector-account-second", "alternate", strings.Repeat("b", 64), "https://issuer.example/second"
	form = openAccountForm(t, s, second, plan)
	choices, err := s.connectorFormAccounts(ctx, form)
	if err != nil || len(choices.Accounts) != 1 || choices.Accounts[0].Ref != ref {
		t.Fatalf("paired intake could not select its compatible account: %v", err)
	}
	form.AccountRef = ref
	assertMismatchedAccountRejected(t, s, second, form)
	second.Request = "request-account-third"
	form = openAccountForm(t, s, second, plan)
	form.AccountRef = ref
	activateAccountForm(t, s, second, form, cv1.ProviderAccount("verified-owner"))
	if _, err := s.forgetConnectorCredential(ctx, first); err != nil {
		t.Fatal(err)
	}
	db, err := Open(ctx, s.deps.DBPath, connectorFormTestKey)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	reopened := connectorFormOps{New("credential-broker", db, s.deps, nil)}
	_, err = reopened.acquireConnector(ctx, firstLease)
	testkit.Deny(t, "adr.connector-credential-accounts.independent-binding", herrors.CodeOf(err) == herrors.CodeForbidden)
	second.Pin, second.Capability = plan.Pin(), "connectors.use"
	lease, err := reopened.acquireConnector(ctx, cv1.AcquireConnectorReq{
		Binding: second, Destination: plan.Destination, Operation: plan.Operation,
	})
	if err != nil || lease.Fields["api_key"] != secret {
		t.Fatalf("the remaining binding lost access after reopening: %v", err)
	}
	actual, err := reopened.loadConnectorForm(ctx, second.Request)
	if err != nil || actual.version.id != ready.version.id {
		t.Fatalf("account reuse replaced the published version: %v", err)
	}
}

func checkForeignAccountRejected(t *testing.T, s connectorFormOps, binding cv1.ConnectorBinding, plan cv1.ConnectorBindingPlan, ref string) {
	t.Helper()
	binding.Request, binding.Owner = "request-account-foreign", "bob"
	plan.Connector = "connector-account-foreign"
	r := openAccountForm(t, s, binding, plan)
	r.AccountRef = ref
	if _, err := s.submitConnectorForm(t.Context(), r); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("another owner linked the account: %v", err)
	}
	f, err := s.loadConnectorForm(t.Context(), binding.Request)
	if err != nil || f.state != "open" {
		t.Fatalf("an invalid selection consumed the request: %v", err)
	}
}

func openAccountForm(t *testing.T, s connectorFormOps, b cv1.ConnectorBinding, plan cv1.ConnectorBindingPlan) cv1.SubmitConnectorFormReq {
	t.Helper()
	form, err := s.openConnectorForm(t.Context(), cv1.OpenConnectorFormReq{
		Binding: b, Plan: plan, Loopback: true, ExpiresAt: s.deps.Now().Add(time.Minute).Unix(),
		Definition: cv1.FormDefinition{Fields: []cv1.FormField{{ID: "api_key", Kind: "text", Max: 2048,
			Required: true, Sensitive: true, Label: cv1.CredentialFieldLabel("api_key")}}},
	})
	if err != nil || form.BrowserTicket == "" {
		t.Fatalf("open account intake: %v", err)
	}
	return cv1.SubmitConnectorFormReq{Request: b.Request, BrowserTicket: form.BrowserTicket, Loopback: true}
}

func activateAccountForm(t *testing.T, s connectorFormOps, b cv1.ConnectorBinding, submit cv1.SubmitConnectorFormReq, account string) {
	t.Helper()
	state, err := s.submitConnectorForm(t.Context(), submit)
	if err != nil || state.State != "pending" {
		t.Fatalf("stage account binding: %s %v", state.State, err)
	}
	if state, err := s.settleConnectorForm(t.Context(), cv1.SettleConnectorFormReq{Binding: b, Outcome: cv1.ConnectorConfirmed, Account: account}); err != nil || state.State != "ready" {
		t.Fatalf("publish account binding: %s %v", state.State, err)
	}
}

func assertMismatchedAccountRejected(t *testing.T, s connectorFormOps, b cv1.ConnectorBinding, form cv1.SubmitConnectorFormReq) {
	t.Helper()
	if state, err := s.submitConnectorForm(t.Context(), form); err != nil || state.State != "pending" {
		t.Fatalf("stage selected account: %s %v", state.State, err)
	}
	verdict := cv1.SettleConnectorFormReq{Binding: b, Outcome: cv1.ConnectorConfirmed, Account: cv1.ProviderAccount("different-owner")}
	if state, err := s.settleConnectorForm(t.Context(), verdict); err != nil || state.State != "rejected" {
		t.Fatalf("wrong provider account was accepted: %s %v", state.State, err)
	}
}
