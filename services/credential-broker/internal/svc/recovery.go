package svc

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/shared/store"
)

const evidenceContext = "h-hub source recovery evidence v1\x00"
const evidenceTTL = 5 * time.Minute

type RecoveryEvidence struct {
	Payload   json.RawMessage
	Signature []byte
}

type recoveryDecision struct {
	Binding, Passport string
}

type recoveryCheckpoint struct {
	Backup   string
	Time     time.Time
	Bindings map[string]recoveryDecision
}

type RecoveryReport struct {
	Retained, Reauthorize, Relink int
}

func ExportRecovery(ctx context.Context, s *Server, pins []cv1.RecoveryPin, backup string, key ed25519.PrivateKey) (RecoveryEvidence, error) {
	var out RecoveryEvidence
	requests, err := recoveryRequests(ctx, s.db)
	if err != nil {
		return out, err
	}
	index := recoveryPins(pins)
	checkpoint := recoveryCheckpoint{Backup: backup, Time: s.deps.Now(), Bindings: make(map[string]recoveryDecision)}
	for _, request := range requests {
		f, err := readConnectorForm(ctx, s.db, request)
		if err != nil {
			return out, err
		}
		if decision, ok := currentRecoveryDecision(ctx, s, f, index[request]); ok {
			checkpoint.Bindings[request] = decision
		}
	}
	out.Payload, err = json.Marshal(checkpoint)
	if err != nil {
		return out, fmt.Errorf("encode source recovery decisions: %w", err)
	}
	out.Signature = ed25519.Sign(key, append([]byte(evidenceContext), out.Payload...))
	return out, nil
}

type RestoreRecovery struct {
	Backup   string
	Pins     []cv1.RecoveryPin
	Evidence *RecoveryEvidence
	Key      ed25519.PublicKey
}

func ReconcileRecovery(ctx context.Context, s *Server, input RestoreRecovery) (RecoveryReport, error) {
	checkpoint, err := verifyRecoveryEvidence(input, s.deps.Now())
	if err != nil {
		return RecoveryReport{}, err
	}
	requests, err := recoveryRequests(ctx, s.db)
	if err != nil {
		return RecoveryReport{}, err
	}
	index := recoveryPins(input.Pins)
	dispositions := make(map[string]string, len(requests))
	var report RecoveryReport
	for _, request := range requests {
		f, err := readConnectorForm(ctx, s.db, request)
		if err != nil {
			return report, err
		}
		disposition := recoveryDisposition(ctx, s, f, index[request], checkpoint.Bindings[request])
		dispositions[request] = disposition
		switch disposition {
		case "":
			report.Retained++
		case "relink":
			report.Relink++
		default:
			report.Reauthorize++
		}
	}
	return report, applyRecoveryDispositions(ctx, s, dispositions)
}

func verifyRecoveryEvidence(in RestoreRecovery, now time.Time) (recoveryCheckpoint, error) {
	var out recoveryCheckpoint
	if in.Evidence == nil {
		return out, nil
	}
	signed := in.Evidence
	if !ed25519.Verify(in.Key, append([]byte(evidenceContext), signed.Payload...), signed.Signature) ||
		json.Unmarshal(signed.Payload, &out) != nil {
		return out, fmt.Errorf("untrusted keyring recovery evidence")
	}
	if out.Backup != in.Backup || out.Time.After(now.Add(time.Second)) || !now.Before(out.Time.Add(evidenceTTL)) {
		return out, fmt.Errorf("keyring recovery evidence is stale or for another backup")
	}
	return out, nil
}

func currentRecoveryDecision(ctx context.Context, s *Server, f connectorForm, pin cv1.RecoveryPin) (recoveryDecision, bool) {
	if !matchesRecoveryPin(f, pin) || s.deps.CheckGrant == nil {
		return recoveryDecision{}, false
	}
	grant, err := s.deps.CheckGrant(ctx, sv1.CheckGrantReq{
		Owner: f.binding.Owner, Space: f.binding.Space, ConnectorTarget: f.plan.Target, Capabilities: connectorLeaseCapabilities(f),
	})
	if err != nil || grant.Passport == "" {
		return recoveryDecision{}, false
	}
	frame := struct {
		Pin                                                 cv1.RecoveryPin
		Scope, Fields, Account, Version, Source, Item, Mode string
	}{pin, f.binding.Scope, f.binding.Fields, f.version.account, f.version.id, f.version.source, f.version.item, f.version.mode}
	raw, err := json.Marshal(frame)
	if err != nil {
		return recoveryDecision{}, false
	}
	return recoveryDecision{Binding: fmt.Sprintf("%x", sha256.Sum256(raw)), Passport: grant.Passport}, true
}

func matchesRecoveryPin(f connectorForm, pin cv1.RecoveryPin) bool {
	return f.state == "ready" && f.version.state == "published" && f.version.id != "" && f.plan.Valid() &&
		pin.Request == f.binding.Request && pin.Connector == f.plan.Connector && pin.Digest == f.plan.Digest &&
		pin.Owner == f.binding.Owner && pin.Space == f.binding.Space && pin.Recipe == f.binding.Recipe && pin.CatalogDigest != ""
}

func recoveryDisposition(ctx context.Context, s *Server, f connectorForm, pin cv1.RecoveryPin, witness recoveryDecision) string {
	decision, ok := currentRecoveryDecision(ctx, s, f, pin)
	if !ok || decision != witness {
		return "reauthorize"
	}
	if f.version.source == sqlCipher {
		return ""
	}
	if !recoverySourceCompatible(s.deps.Sources, f) {
		return "relink"
	}
	if _, err := readSourcedConnectorAccess(connectorFormOps{s}, ctx, f); err != nil {
		return "relink"
	}
	return ""
}

func recoverySourceCompatible(s *ConnectorSources, f connectorForm) bool {
	if f.version.mode != externalManaged {
		return true
	}
	if s != nil {
		for _, item := range s.external {
			if item.Source == f.version.source && item.Item == f.version.item && item.Owner == f.binding.Owner &&
				item.Space == f.binding.Space && item.Provider == f.plan.Provider && item.Purpose == f.plan.Purpose {
				return true
			}
		}
	}
	return false
}

func recoveryPins(pins []cv1.RecoveryPin) map[string]cv1.RecoveryPin {
	out := make(map[string]cv1.RecoveryPin, len(pins))
	for _, pin := range pins {
		if _, duplicate := out[pin.Request]; duplicate {
			out[pin.Request] = cv1.RecoveryPin{}
			continue
		}
		out[pin.Request] = pin
	}
	return out
}

func recoveryRequests(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT id FROM fsm_machines WHERE kind='connector-form' AND state NOT IN ('expired','rejected') ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("read recovered bindings: %w", err)
	}
	requests, err := store.CollectRows(rows, []string{}, func(row store.RowScanner) (string, error) {
		var id string
		err := row.Scan(&id)
		return id, err //nolint:wrapcheck // CollectRows adds row context
	})
	if err != nil {
		return nil, fmt.Errorf("read recovered binding IDs: %w", err)
	}
	return requests, nil
}

func applyRecoveryDispositions(ctx context.Context, s *Server, dispositions map[string]string) error {
	requests := make([]string, 0, len(dispositions))
	for request := range dispositions {
		requests = append(requests, request)
	}
	slices.Sort(requests)
	if err := store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error {
		for _, request := range requests {
			if reason := dispositions[request]; reason != "" {
				if err := closeRecoveredBinding(ctx, tx, request, reason, s.deps.Now()); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		return fmt.Errorf("record recovered binding dispositions: %w", err)
	}
	return nil
}

func closeRecoveredBinding(ctx context.Context, tx *sql.Tx, request, reason string, now time.Time) error {
	f, err := readConnectorForm(ctx, tx, request)
	if err != nil {
		return err
	}
	if err := closeConnectorFormAs(ctx, tx, f, now, "keyring-recovery"); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, "UPDATE connector_forms SET recovery_disposition=?2 WHERE request=?1", request, reason)
	return connectorFormWrite(res, err)
}
