//go:build hhubdb && libsqlite3

package svc

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/edges"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestConnectorLeaseChecksUseAndCurrentGrant(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-credential-accounts.independent-binding")
	s, req, secret := connectorIssueFixture(t)
	client, other, granted := connectorLeaseClients(t, s)
	for _, changed := range []func(*cv1.AcquireConnectorReq){
		func(r *cv1.AcquireConnectorReq) { r.Binding.Owner = "bob" },
		func(r *cv1.AcquireConnectorReq) { r.Binding.Pin.Digest = strings.Repeat("c", 64) },
		func(r *cv1.AcquireConnectorReq) { r.Destination = "https://another.example/mcp" },
		func(r *cv1.AcquireConnectorReq) { r.Operation = "GET" },
	} {
		trial := req
		changed(&trial)
		assertConnectorLeaseRefused(t, client, trial)
	}
	assertConnectorLeaseRefused(t, other, req)
	got, err := client.AcquireConnector(t.Context(), req)
	if err != nil || got.Fields["api_key"] != secret || got.Decision == "" {
		t.Fatalf("the approved connector could not acquire its lease: %v", err)
	}
	assertConnectorOutcomeEvidence(t, s, client, got.Decision)
	granted.Store(false)
	assertConnectorLeaseRefused(t, client, req)
}

func connectorIssueFixture(t *testing.T) (connectorFormOps, cv1.AcquireConnectorReq, string) {
	t.Helper()
	s, req, secret := stagedConnectorIssueFixture(t)
	if out, err := s.settleConnectorForm(t.Context(), cv1.SettleConnectorFormReq{Binding: req.Binding, Outcome: cv1.ConnectorConfirmed}); err != nil || out.State != "ready" {
		t.Fatalf("publish fixture account: %s %v", out.State, err)
	}
	return s, req, secret
}

func stagedConnectorIssueFixture(t *testing.T) (connectorFormOps, cv1.AcquireConnectorReq, string) {
	t.Helper()
	s := connectorFormTestBroker(t)
	b := cv1.ConnectorBinding{Request: "request-approved-lease", Owner: "alice", Space: "space-a",
		Recipe: "remote:fixture@1", Scope: "approved-use", Fields: "api_key", Capability: "connectors.manage"}
	p := cv1.ConnectorBindingPlan{Connector: "connector-approved-lease", Digest: strings.Repeat("a", 64), Requirement: "api",
		Provider: "https://fixture.example", Purpose: strings.Repeat("b", 64), Destination: "https://fixture.example/mcp",
		Operation: "mcp", Consumer: "egress-gateway", Capabilities: "connectors.manage,tools.use"}
	b.Pin = p.Pin()
	input := openAccountForm(t, s, b, p)
	secret := rand.Text()
	sealBrokerForm(t, s, &input, map[string]string{"api_key": secret})
	if out, err := s.submitConnectorForm(t.Context(), input); err != nil || out.State != "pending" {
		t.Fatalf("stage fixture account: %s %v", out.State, err)
	}
	return s, cv1.AcquireConnectorReq{Binding: b, Destination: p.Destination, Operation: p.Operation, Route: "read"}, secret
}

func connectorLeaseClients(t *testing.T, s connectorFormOps) (cv1.Client, cv1.Client, *atomic.Bool) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const egress, other = "egress-gateway", "channel-hub"
	s.deps.Issuer = pub
	s.deps.EdgeTab = edges.Table{s.sub: {egress: {"AcquireConnector": true, "ObserveConnectorUse": true}, other: {"AcquireConnector": true}}}
	granted := &atomic.Bool{}
	granted.Store(true)
	s.deps.CheckGrant = func(_ context.Context, r sv1.CheckGrantReq) (sv1.CheckGrantResp, error) {
		if slices.Contains(r.Capabilities, "tools.use") || granted.Load() {
			return sv1.CheckGrantResp{Passport: "fixture-current-passport"}, nil
		}
		return sv1.CheckGrantResp{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	server := httptest.NewServer(s.Mux())
	t.Cleanup(server.Close)
	return leaseClient(t, server.URL, key, egress), leaseClient(t, server.URL, key, other), granted
}

func leaseClient(t *testing.T, base string, key ed25519.PrivateKey, caller string) cv1.Client {
	t.Helper()
	token, err := auth.Sign(key, "service", fmt.Appendf(nil, `{"sub":%q,"aud":["credential-broker"],"exp":%d}`,
		caller, time.Now().Add(2*time.Minute).Unix()))
	if err != nil {
		t.Fatal(err)
	}
	return cv1.Client{T: cv1.HTTP{C: httpapi.NewClient(base, token)}}
}

func assertConnectorLeaseRefused(t *testing.T, client cv1.Client, req cv1.AcquireConnectorReq) {
	t.Helper()
	got, err := client.AcquireConnector(t.Context(), req)
	testkit.Deny(t, "adr.connector-credential-accounts.independent-binding",
		herrors.CodeOf(err) == herrors.CodeForbidden && got.Lease == "" && len(got.Fields) == 0)
}
