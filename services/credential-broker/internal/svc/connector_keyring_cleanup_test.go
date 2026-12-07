//go:build hhubkeyring && hhubdb && libsqlite3

package svc

import (
	"crypto/rand"
	"errors"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	"github.com/letya999/h-hub/services/credential-broker/internal/keyring"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestSecretServiceDeletesDiscardedDrafts(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.credential-sources.selected-backend")
	p := newKeyringProof(t)
	ctx := t.Context()
	now := time.Now()
	p.s.deps.Now = func() time.Time { return now }
	client, _, _ := connectorLeaseClients(t, p.s)
	closed, browser := stageKeyringDraft(t, p, client, "request-keyring-cancel-draft")
	expired, _ := stageKeyringDraft(t, p, client, "request-keyring-expire-draft")
	kept, _ := stageKeyringDraft(t, p, client, "request-keyring-published-draft")
	if state, err := p.s.settleConnectorForm(ctx, cv1.SettleConnectorFormReq{Binding: kept.binding, Outcome: cv1.ConnectorConfirmed}); err != nil || state.State != "ready" {
		t.Fatalf("publish the surviving version: %s %v", state.State, err)
	}
	browser.Cancel, browser.Ciphertext = true, nil
	if state, err := p.s.submitConnectorForm(ctx, browser); err != nil || state.State != "rejected" {
		t.Fatalf("cancel draft: %s %v", state.State, err)
	}
	now = now.Add(2 * time.Minute)
	if _, err := connectorFormMachine.Sweep(ctx, p.s.db, now, 16, clearConnectorIntake); err != nil {
		t.Fatal(err)
	}
	checkKeyringCleanupRetry(t, p, closed.version.item)
	p.s = reopenOAuthBroker(t, connectorOAuthOps{p.s}).connectorFormOps
	now = now.Add(time.Minute)
	if err := sweepKeyringDrafts(ctx, p.s.Server); err != nil {
		t.Fatal(err)
	}
	assertKeyringCleanupScope(t, p, closed, expired, kept)
}

func stageKeyringDraft(t *testing.T, p keyringProof, client cv1.Client, request string) (connectorForm, cv1.SubmitConnectorFormReq) {
	t.Helper()
	req := p.req
	req.Binding.Request, req.Verify = request, true
	browser := openAccountForm(t, p.s, req.Binding, p.plan)
	sealBrokerForm(t, p.s, &browser, map[string]string{"api_key": rand.Text()})
	if state, err := p.s.submitConnectorForm(t.Context(), browser); err != nil || state.State != "pending" {
		t.Fatalf("stage draft: %s %v", state.State, err)
	}
	stale, err := p.s.loadConnectorForm(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.AcquireConnector(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	return stale, browser
}

func checkKeyringCleanupRetry(t *testing.T, p keyringProof, item string) {
	t.Helper()
	deps := p.s.deps
	var err error
	deps.Sources, err = NewConnectorSources(keyring.Configuration{Managed: "system",
		SecretService: map[string]string{"system": "/run/hhub-keyring/unavailable.sock"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := sweepKeyringDrafts(ctx, New(p.s.sub, p.s.db, deps, nil)); err == nil {
		t.Fatal("unavailable keyring acknowledged deletion")
	}
	if _, err := p.source.Resolve(ctx, item, true); err != nil {
		t.Fatalf("draft was absent before replay: %v", err)
	}
}

func assertKeyringCleanupScope(t *testing.T, p keyringProof, closed, expired, kept connectorForm) {
	t.Helper()
	ctx := t.Context()
	for _, draft := range []connectorForm{closed, expired} {
		_, err := p.source.Resolve(ctx, draft.version.item, true)
		testkit.Deny(t, "adr.credential-sources.selected-backend", errors.Is(err, keyring.ErrMissing))
		backend := secretServiceSource{p.source}
		if err := writeConnectorCandidate(p.s, ctx, draft, backend); !errors.Is(err, herrors.ErrStale) {
			t.Fatalf("stale write could recreate a deleted draft: %v", err)
		}
	}
	if err := sweepKeyringDrafts(ctx, p.s.Server); err != nil {
		t.Fatalf("repeat cleanup: %v", err)
	}
	if _, err := p.source.Resolve(ctx, kept.version.item, true); err != nil {
		t.Fatalf("cleanup removed a published version: %v", err)
	}
	if _, err := p.source.Resolve(ctx, "proof-external", false); err != nil {
		t.Fatalf("cleanup removed an external item: %v", err)
	}
}
