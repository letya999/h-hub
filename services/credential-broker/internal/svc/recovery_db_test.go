//go:build hhubdb && libsqlite3

package svc

import (
	"crypto/ed25519"
	"crypto/rand"
	"path/filepath"
	"strings"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestKeyringRestorePreservesOnlyReconciledBindings(t *testing.T) {
	t.Parallel()
	const invariant = "adr.keyring-recovery.coherent-restore"
	testkit.Req(t, invariant)
	source, retained, secret := connectorIssueFixture(t)
	revoked := otherRecoveryBinding(t, source, retained, "recovery-revoked", "")
	gap := otherRecoveryBinding(t, source, retained, "recovery-unknown", "")
	relink := otherRecoveryBinding(t, source, retained, "recovery-external", "external")
	pins := collectFixturePins(t, source, retained, revoked, gap, relink)
	restored := reopenRecoverySnapshot(t, source)
	if _, err := source.forgetConnectorCredential(t.Context(), revoked.Binding); err != nil {
		t.Fatal(err)
	}
	key, signer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("e", 64)
	proof, err := ExportRecovery(t.Context(), source.Server, []cv1.RecoveryPin{pins[0], pins[1], pins[3]}, id, signer)
	if err != nil {
		t.Fatal(err)
	}
	report, err := ReconcileRecovery(t.Context(), restored.Server, RestoreRecovery{Backup: id, Pins: pins, Key: key, Evidence: &proof})
	if err != nil || report != (RecoveryReport{Retained: 1, Reauthorize: 2, Relink: 1}) {
		t.Fatalf("unexpected recovery decisions: %+v %v", report, err)
	}
	client, _, _ := connectorLeaseClients(t, restored)
	got, err := client.AcquireConnector(t.Context(), retained)
	if err != nil || got.Fields["api_key"] != secret {
		t.Fatalf("the unaffected shared account lost its working lease: %v", err)
	}
	for _, denied := range []cv1.AcquireConnectorReq{revoked, gap, relink} {
		got, err := client.AcquireConnector(t.Context(), denied)
		testkit.Deny(t, invariant, herrors.CodeOf(err) == herrors.CodeForbidden && got.Lease == "" && len(got.Fields) == 0)
	}
	state, err := restored.loadConnectorForm(t.Context(), relink.Binding.Request)
	if err != nil || state.recovery != "relink" {
		t.Fatalf("missing relink disposition: %v", err)
	}
}

func TestRecoveryEvidenceCannotBeSubstitutedOrReused(t *testing.T) {
	t.Parallel()
	source, req, _ := connectorIssueFixture(t)
	key, signer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("d", 64)
	pins := collectFixturePins(t, source, req)
	signed, err := ExportRecovery(t.Context(), source.Server, pins, id, signer)
	if err != nil {
		t.Fatal(err)
	}
	input := RestoreRecovery{Backup: id, Pins: pins, Key: key, Evidence: &signed}
	now := source.deps.Now()
	if _, err := verifyRecoveryEvidence(input, now.Add(evidenceTTL)); err == nil {
		t.Fatal("accepted expired keyring recovery evidence")
	}
	input.Backup = strings.Repeat("b", 64)
	if _, err := verifyRecoveryEvidence(input, now); err == nil {
		t.Fatal("accepted evidence for another checkpoint")
	}
	input.Backup = id
	input.Evidence.Signature[0] ^= 1
	if _, err := verifyRecoveryEvidence(input, now); err == nil {
		t.Fatal("accepted evidence from an untrusted signer")
	}
}

func collectFixturePins(t *testing.T, source connectorFormOps, requests ...cv1.AcquireConnectorReq) []cv1.RecoveryPin {
	t.Helper()
	pins := make([]cv1.RecoveryPin, 0, len(requests))
	for _, req := range requests {
		f, err := source.loadConnectorForm(t.Context(), req.Binding.Request)
		if err != nil {
			t.Fatal(err)
		}
		pins = append(pins, cv1.RecoveryPin{Connector: f.plan.Connector, Request: f.binding.Request,
			Owner: f.binding.Owner, Space: f.binding.Space, Recipe: f.binding.Recipe, Digest: f.plan.Digest, CatalogDigest: f.plan.Digest})
	}
	return pins
}

func reopenRecoverySnapshot(t *testing.T, source connectorFormOps) connectorFormOps {
	t.Helper()
	if _, err := source.snapshot(t.Context(), cv1.SnapshotReq{}); err != nil {
		t.Fatal(err)
	}
	deps := source.deps
	deps.DBPath = filepath.Join(filepath.Dir(deps.DBPath), "broker-snapshot.db")
	db, err := Open(t.Context(), deps.DBPath, connectorFormTestKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return connectorFormOps{New(source.sub, db, deps, nil)}
}

func otherRecoveryBinding(t *testing.T, s connectorFormOps, in cv1.AcquireConnectorReq, id, external string) cv1.AcquireConnectorReq {
	t.Helper()
	f, err := s.loadConnectorForm(t.Context(), in.Binding.Request)
	if err != nil {
		t.Fatal(err)
	}
	binding, plan := f.binding, f.plan
	binding.Request, plan.Connector = id, id+"-connector"
	if external != "" {
		plan.Provider += "/external"
	}
	binding.Pin = plan.Pin()
	proof := openAccountForm(t, s, binding, plan)
	if external == "" {
		proof.AccountRef = cv1.CredentialAccountPrefix + f.version.account
	} else {
		sealBrokerForm(t, s, &proof, map[string]string{"api_key": rand.Text()})
	}
	activateAccountForm(t, s, binding, proof, "")
	if external != "" {
		markFixtureExternal(t, s, binding.Request)
	}
	in.Binding = binding
	return in
}

func markFixtureExternal(t *testing.T, s connectorFormOps, request string) {
	t.Helper()
	f, err := s.loadConnectorForm(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(t.Context(), "UPDATE connector_versions SET source_mode=?,source_item=?,material=NULL WHERE id=?",
		externalManaged, "absent-item", f.version.id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(t.Context(), "UPDATE connector_accounts SET source='absent-keychain' WHERE id=?", f.version.account); err != nil {
		t.Fatal(err)
	}
}
