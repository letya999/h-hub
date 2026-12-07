//go:build hhubkeyring && hhubdb && libsqlite3

package svc

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	"github.com/letya999/h-hub/services/credential-broker/internal/keyring"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

const keyringFixtureSocket = "/run/hhub-keyring/bus.sock"
const secretsBus = "org.freedesktop.secrets"
const secretsRoot = "/org/freedesktop/secrets"

type keyringProof struct {
	s       connectorFormOps
	source  keyring.SecretService
	req     cv1.AcquireConnectorReq
	plan    cv1.ConnectorBindingPlan
	fixture string
}

func TestSecretServiceSourceIsolationAndReplay(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.credential-sources.selected-backend", "adr.credential-lifecycle.auditable-replay")
	proof := newKeyringProof(t)
	input := openAccountForm(t, proof.s, proof.req.Binding, proof.plan)
	secret := rand.Text()
	sealBrokerForm(t, proof.s, &input, map[string]string{"api_key": secret})
	res, err := proof.s.submitConnectorForm(t.Context(), input)
	if err != nil || res.State != "pending" {
		t.Fatalf("stage managed write: %s %v", res.State, err)
	}
	staged := interruptKeyringWrite(t, proof)
	proof.s = restartKeyringBroker(t, proof.s)
	restartProofKeyring(t, proof)
	client, _, _ := connectorLeaseClients(t, proof.s)
	req := proof.req
	req.Verify = true
	lease, err := client.AcquireConnector(t.Context(), req)
	if err != nil || lease.Fields["api_key"] != secret || lease.Decision == "" {
		t.Fatalf("resume managed write and issue its version: %v", err)
	}
	if err := client.SettleConnectorUse(t.Context(), cv1.ConnectorOutcomeReq{Decision: lease.Decision, Result: cv1.ConnectorConfirmed}); err != nil {
		t.Fatal(err)
	}
	assertPublishedSource(t, proof, staged, lease.Decision)
	checkLockedKeyring(t, proof, client, staged, secret)
	checkExternalKeyringItem(t, proof, client)
	checkUnavailableKeyring(t, proof)
}

func newKeyringProof(t *testing.T) keyringProof {
	t.Helper()
	fixture := testkit.Env("HHUB_TEST_KEYRING_CONTAINER", "")
	if !strings.HasPrefix(fixture, "hhub-keyring-proof-") {
		t.Fatal("run the dedicated keyring-sources scenario")
	}
	source, err := keyring.NewSecretService(keyringFixtureSocket)
	if err != nil {
		t.Fatal(err)
	}
	s := connectorFormTestBroker(t)
	b := cv1.ConnectorBinding{Request: "request-keyring-managed", Owner: "alice", Space: "space-keyring",
		Recipe: "remote:keyring-fixture@1", Scope: "approved-keyring-use", Fields: "api_key", Capability: "connectors.use"}
	p := cv1.ConnectorBindingPlan{Target: "fixture", Connector: "connector-keyring-managed", Digest: strings.Repeat("a", 64), Requirement: "api",
		Provider: "https://fixture.example", Purpose: strings.Repeat("b", 64), Destination: "https://fixture.example/mcp",
		Operation: "mcp", Consumer: "egress-gateway", Capabilities: "connectors.use"}
	b.Pin = p.Pin()
	external := keyring.ExternalItem{Source: "system", Owner: b.Owner, Space: b.Space, Provider: p.Provider, Purpose: p.Purpose}
	good, missing := external, external
	good.Item, missing.Item = "proof-external", "proof-missing"
	s.deps.Sources, err = NewConnectorSources(keyring.Configuration{Managed: "system",
		SecretService: map[string]string{"system": keyringFixtureSocket},
		External:      map[string]keyring.ExternalItem{"external": good, "missing": missing}})
	if err != nil {
		t.Fatal(err)
	}
	req := cv1.AcquireConnectorReq{Binding: b, Destination: p.Destination, Operation: p.Operation, Route: "read"}
	return keyringProof{s: s, source: source, req: req, plan: p, fixture: fixture}
}

func interruptKeyringWrite(t *testing.T, p keyringProof) connectorVersion {
	t.Helper()
	ctx := t.Context()
	if _, err := p.s.db.ExecContext(ctx, `CREATE TRIGGER interrupt_keyring_write BEFORE UPDATE OF state ON fsm_machines
		WHEN OLD.kind='credential-version' AND OLD.state='writing' AND NEW.state='staged'
		BEGIN SELECT RAISE(ABORT, 'fixture interrupted source write'); END`); err != nil {
		t.Fatal(err)
	}
	req := p.req
	req.Verify = true
	got, err := p.s.acquireConnector(ctx, req)
	testkit.Deny(t, "adr.credential-lifecycle.auditable-replay", err != nil && got.Lease == "" && len(got.Fields) == 0)
	pending, err := p.s.loadConnectorForm(ctx, p.req.Binding.Request)
	if err != nil || pending.version.state != "writing" || len(pending.version.material) == 0 {
		t.Fatalf("the source write intent was lost: %v", err)
	}
	raw, err := p.source.Resolve(ctx, pending.version.item, true)
	if err != nil || !bytes.Equal(raw, pending.version.material) {
		t.Fatalf("the fixture did not fail after the Secret Service write: %v", err)
	}
	assertNoIssuedCredential(t, p.s)
	return pending.version
}

func restartKeyringBroker(t *testing.T, old connectorFormOps) connectorFormOps {
	t.Helper()
	if err := old.db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(t.Context(), old.deps.DBPath, connectorFormTestKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := db.ExecContext(t.Context(), "DROP TRIGGER interrupt_keyring_write"); err != nil {
		t.Fatal(err)
	}
	return connectorFormOps{New(old.sub, db, old.deps, nil)}
}

func restartProofKeyring(t *testing.T, p keyringProof) {
	t.Helper()
	if err := testkit.NewDocker(t).Restart(t.Context(), p.fixture); err != nil {
		t.Fatal(err)
	}
	testkit.Poll(t, 20*time.Second, 200*time.Millisecond, func() bool { return p.source.Check(t.Context()) == nil })
}

func assertPublishedSource(t *testing.T, p keyringProof, staged connectorVersion, decision string) {
	t.Helper()
	ctx := t.Context()
	if out, err := p.s.settleConnectorForm(ctx, cv1.SettleConnectorFormReq{Binding: p.req.Binding, Outcome: cv1.ConnectorConfirmed}); err != nil || out.State != "ready" {
		t.Fatalf("publish managed source version: %s %v", out.State, err)
	}
	var versions, outcomes int
	err := p.s.db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM connector_versions WHERE account=?1 AND material IS NULL),
		(SELECT count(*) FROM issue_decisions d JOIN outcomes o ON o.decision=d.id
			WHERE d.version=?2 AND d.id=?3 AND o.result='succeeded')`, staged.account, staged.id, decision).Scan(&versions, &outcomes)
	if err != nil || versions != 1 || outcomes != 1 {
		t.Fatalf("version, issuance and outcome did not settle once: %d %d %v", versions, outcomes, err)
	}
	paths := keyringItems(t, staged.item)
	if len(paths) != 1 {
		t.Fatalf("managed write recovery created %d items", len(paths))
	}
}

func checkLockedKeyring(t *testing.T, p keyringProof, client cv1.Client, staged connectorVersion, secret string) {
	t.Helper()
	// A stale local envelope must never authorize a read from the wrong source.
	if _, err := p.s.db.ExecContext(t.Context(), "UPDATE connector_versions SET material=?2 WHERE id=?1", staged.id, staged.material); err != nil {
		t.Fatal(err)
	}
	bus := connectProofKeyring(t)
	var paths []dbus.ObjectPath
	var prompt dbus.ObjectPath
	err := bus.Object(secretsBus, secretsRoot).CallWithContext(t.Context(), "org.freedesktop.Secret.Service.Lock", 0,
		[]dbus.ObjectPath{secretsRoot + "/collection/login"}).Store(&paths, &prompt)
	if err != nil || len(paths) != 1 || prompt != "/" {
		t.Fatalf("lock fixture collection: %v", err)
	}
	got, err := client.AcquireConnector(t.Context(), p.req)
	assertKeyringRefusal(t, got, err, "locked")
	restartProofKeyring(t, p)
	if got, err := client.AcquireConnector(t.Context(), p.req); err != nil || got.Fields["api_key"] != secret {
		t.Fatalf("unlock did not recover access to the original version: %v", err)
	}
}

func checkExternalKeyringItem(t *testing.T, p keyringProof, client cv1.Client) {
	t.Helper()
	req := p.req
	req.Binding.Request = "request-keyring-external"
	req.Verify = true
	input := openAccountForm(t, p.s, req.Binding, p.plan)
	input.ExternalRef = "unregistered"
	_, err := p.s.submitConnectorForm(t.Context(), input)
	testkit.Deny(t, "adr.credential-sources.selected-backend", herrors.CodeOf(err) == herrors.CodeForbidden)
	input.ExternalRef = "external"
	if got, err := p.s.submitConnectorForm(t.Context(), input); err != nil || got.State != "pending" {
		t.Fatalf("link registered external item: %s %v", got.State, err)
	}
	if got, err := client.AcquireConnector(t.Context(), req); err != nil || got.Fields["api_key"] != "fixture-external-value" {
		t.Fatalf("read external-managed secret: %v", err)
	}
	req.Binding.Request = "request-keyring-missing"
	input = openAccountForm(t, p.s, req.Binding, p.plan)
	input.ExternalRef = "missing"
	if got, err := p.s.submitConnectorForm(t.Context(), input); err != nil || got.State != "pending" {
		t.Fatalf("prepare missing registered item: %s %v", got.State, err)
	}
	got, err := client.AcquireConnector(t.Context(), req)
	assertKeyringRefusal(t, got, err, "missing")
}

func checkUnavailableKeyring(t *testing.T, p keyringProof) {
	t.Helper()
	deps := p.s.deps
	var err error
	deps.Sources, err = NewConnectorSources(keyring.Configuration{Managed: "system",
		SecretService: map[string]string{"system": "/run/hhub-keyring/unavailable.sock"}})
	if err != nil {
		t.Fatal(err)
	}
	s := connectorFormOps{New(p.s.sub, p.s.db, deps, nil)}
	got, err := s.acquireConnector(t.Context(), p.req)
	assertKeyringRefusal(t, got, err, "unavailable")
}

func assertKeyringRefusal(t *testing.T, got cv1.AcquireResp, err error, want string) {
	t.Helper()
	e, ok := errors.AsType[*herrors.Error](err)
	if !ok || e.Details["source_status"] != want || got.Lease != "" || len(got.Fields) != 0 {
		t.Fatalf("expected source status %q with no lease or fields, got %v", want, err)
	}
	testkit.Deny(t, "adr.credential-sources.selected-backend", true)
}

func keyringItems(t *testing.T, id string) []dbus.ObjectPath {
	t.Helper()
	bus := connectProofKeyring(t)
	var items []dbus.ObjectPath
	if err := bus.Object(secretsBus, secretsRoot+"/collection/login").CallWithContext(t.Context(),
		"org.freedesktop.Secret.Collection.SearchItems", 0, map[string]string{"hhub-version": id}).Store(&items); err != nil {
		t.Fatal(err)
	}
	return items
}

func connectProofKeyring(t *testing.T) *dbus.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	bus, err := dbus.Connect("unix:path="+keyringFixtureSocket, dbus.WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := bus.Close(); err != nil {
			t.Error(err)
		}
	})
	return bus
}
