package svc

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	"github.com/letya999/h-hub/services/credential-broker/internal/keyring"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

func submitSourcedConnectorCredential(s connectorFormOps, ctx context.Context, f connectorForm, external string, fields map[string]string) (cv1.ConnectorFormState, error) {
	v, err := sourcedConnectorSubmission(s, ctx, f, external, fields)
	if err != nil {
		return cv1.ConnectorFormState{}, err
	}
	err = store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error {
		return submitConnectorIntake(ctx, tx, f, s.deps.Now(), func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
			if f.state == connectorCorrectionState {
				return replaceConnectorCandidate(ctx, tx, f, v, s.deps.Now())
			}
			return recordSourcedConnectorAccount(ctx, tx, f, v)
		})
	})
	if err != nil && herrors.CodeOf(err) != herrors.CodeConflict {
		return cv1.ConnectorFormState{}, fmt.Errorf("consume credential pairing: %w", err)
	}
	return s.connectorFormState(ctx, f.binding)
}

func sourcedConnectorSubmission(s connectorFormOps, ctx context.Context, f connectorForm, external string, fields map[string]string) (connectorVersion, error) {
	if external != "" {
		if len(fields) != 0 || !f.plan.Valid() {
			return connectorVersion{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		i, err := s.deps.Sources.externalItem(f, external)
		return connectorVersion{source: i.Source, item: i.Item, mode: externalManaged}, err
	}
	data, err := encodeConnectorInput(f, fields)
	if err != nil {
		return connectorVersion{}, err
	}
	defer clear(data)
	name := s.deps.Sources.managedName()
	if err := checkConnectorSource(ctx, s.deps.Sources, name); err != nil {
		return connectorVersion{}, err
	}
	blob, err := s.deps.Sealer.Seal(connectorSealPurpose, f.binding.Request, data)
	if err != nil {
		return connectorVersion{}, fmt.Errorf("seal user credential: %w", err)
	}
	v := connectorVersion{source: name, material: blob}
	if name != sqlCipher {
		v.state = "writing"
	}
	return v, nil
}

func checkConnectorSource(ctx context.Context, sources *ConnectorSources, name string) error {
	backend, err := sources.backend(name)
	if err != nil {
		return err
	}
	if err := backend.Check(ctx); err != nil {
		return unavailableSource(err)
	}
	return nil
}

func readSourcedConnectorAccess(s connectorFormOps, ctx context.Context, f connectorForm) (connectorLeaseMaterial, error) {
	v := f.version
	back, err := s.deps.Sources.backend(v.source)
	if err != nil {
		return connectorLeaseMaterial{}, err
	}
	if v.state == "writing" {
		if err := writeConnectorCandidate(s, ctx, f, back); err != nil {
			return connectorLeaseMaterial{}, err
		}
	}
	raw, err := back.read(ctx, v)
	if err != nil {
		return connectorLeaseMaterial{}, unavailableSource(err)
	}
	if v.mode == externalManaged {
		defer clear(raw)
		fields, err := externalConnectorFields(f, raw)
		return connectorLeaseMaterial{version: v.id, fields: fields}, err
	}
	plain, err := s.deps.Sealer.Open(connectorSealPurpose, v.sealContext, raw)
	if err != nil {
		return connectorLeaseMaterial{}, fmt.Errorf("open user credential: %w", err)
	}
	defer clear(plain)
	fields, err := connectorLeaseFields(f, plain)
	return connectorLeaseMaterial{version: v.id, fields: fields}, err
}

func externalConnectorFields(f connectorForm, raw []byte) (map[string]string, error) {
	fields, err := connectorLeaseFields(f, raw)
	if err == nil && len(f.definition.Fields) > 0 {
		if !validFormValues(f.definition, fields) {
			return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		return fields, nil
	}
	want := cv1.ConnectorFields(f.binding.Fields)
	if err != nil || len(fields) != len(want) {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	for _, field := range want {
		if !validConnectorValue(fields[field]) {
			return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
	}
	return fields, nil
}

func writeConnectorCandidate(s connectorFormOps, ctx context.Context, f connectorForm, source connectorSource) error {
	back, ok := source.(managedConnectorSource)
	if !ok {
		return unavailableSource(keyring.ErrUnavailable)
	}
	s.deps.Sources.keyringWrites.Lock()
	defer s.deps.Sources.keyringWrites.Unlock()
	current, err := s.boundConnectorForm(ctx, f.binding)
	if err != nil {
		return err
	}
	if current.status(s.deps.Now()).State != "pending" || current.version.id != f.version.id {
		return herrors.ErrStale
	}
	if current.version.state == "staged" {
		return nil
	}
	if err := back.WriteManaged(ctx, f.version.item, f.version.material); err != nil {
		return unavailableSource(err)
	}
	err = store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error {
		return confirmConnectorWrite(ctx, tx, f, s.deps.Now())
	})
	if err != nil {
		return fmt.Errorf("commit confirmed credential source write: %w", err)
	}
	return nil
}

func confirmConnectorWrite(ctx context.Context, tx *sql.Tx, f connectorForm, now time.Time) error {
	current, err := readBoundConnectorForm(ctx, tx, f.binding)
	if err != nil {
		return err
	}
	if current.status(now).State != "pending" || current.version.id != f.version.id {
		return herrors.New(herrors.CodeConflict, "err.stale")
	}
	if current.version.state == "staged" {
		return nil
	}
	req := fsm.Request{ID: f.version.id, Event: "written", Actor: "broker", At: now, DeadlineLimit: time.Unix(f.expires, 0)}
	if err := credentialVersionMachine.Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, ch fsm.Change) error {
		res, err := tx.ExecContext(ctx, "UPDATE connector_versions SET material=NULL WHERE id=?1", ch.ID)
		return connectorFormWrite(res, err)
	}); err != nil {
		return fmt.Errorf("confirm credential source write: %w", err)
	}
	return nil
}
