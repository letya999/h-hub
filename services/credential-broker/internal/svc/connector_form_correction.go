package svc

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

type connectorCorrectionOps struct{ connectorFormOps }

func (s connectorCorrectionOps) correctConnectorForm(ctx context.Context, r cv1.SettleConnectorFormReq) (cv1.ConnectorFormState, error) {
	f, err := s.boundConnectorForm(ctx, r.Binding)
	if err != nil || f.state != "pending" || r.Revision != f.revision {
		return f.status(s.deps.Now()), err
	}
	if !f.correctableField(r.Field) {
		r.Outcome, r.Field = cv1.ConnectorReviewRequired, ""
		return s.settleConnectorForm(ctx, r)
	}
	staged, err := readSourcedConnectorAccess(s.connectorFormOps, ctx, f)
	if err != nil {
		return cv1.ConnectorFormState{}, err
	}
	if _, present := staged.fields[r.Field]; present {
		r.Outcome, r.Field = cv1.ConnectorReviewRequired, ""
		return s.settleConnectorForm(ctx, r)
	}
	key, err := newFormKey(s.deps.Sealer, r.Binding.Request)
	if err != nil {
		return cv1.ConnectorFormState{}, err
	}
	return s.reopenConnectorForm(ctx, f, r.Field, strings.Join(slices.Sorted(maps.Keys(staged.fields)), ","), key)
}

func (f connectorForm) correctableField(id string) bool {
	return f.version.state == "staged" && f.version.mode != externalManaged && len(f.oauthProfile) == 0 &&
		slices.ContainsFunc(f.definition.Fields, func(field cv1.FormField) bool {
			return field.ID == id && (field.Mode == "probe" || field.Mode == "optional" || field.Mode == "" && !field.Required)
		})
}

func (s connectorCorrectionOps) reopenConnectorForm(ctx context.Context, f connectorForm, field, received string, key []byte) (cv1.ConnectorFormState, error) {
	out, err := store.Transaction(ctx, s.db, func(tx *sql.Tx) (cv1.ConnectorFormState, error) {
		now := s.deps.Now()
		req := fsm.Request{ID: f.binding.Request, Event: "needs-field", Actor: actorOf(ctx), At: now, DeadlineLimit: time.Unix(f.expires, 0)}
		err := connectorFormMachine.Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
			if err := replaceIntakeAttempt(ctx, tx, f); err != nil {
				return err
			}
			if err := saveIntakeKey(ctx, tx, req.ID, key); err != nil {
				return err
			}
			return connectorFormWrite(tx.ExecContext(ctx, `UPDATE connector_forms SET needed_field=?2,
				received_fields=?3,verification_reason='needs-field',attempt_revision=attempt_revision+1
				WHERE request=?1 AND attempt_revision=?4 AND expires_at>?5`, req.ID, field, received, f.revision, now.Unix()))
		})
		return cv1.ConnectorFormState{State: "open", Revision: f.revision + 1}, err //nolint:wrapcheck // transaction error is wrapped below
	})
	if err != nil {
		return cv1.ConnectorFormState{}, fmt.Errorf("reopen credential verification: %w", err)
	}
	return out, nil
}

func (s connectorCorrectionOps) mergeFormCorrection(ctx context.Context, f connectorForm, fields map[string]string) (map[string]string, error) {
	if fields[f.needed] == "" {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	staged, err := readSourcedConnectorAccess(s.connectorFormOps, ctx, f)
	if err != nil {
		return nil, err
	}
	maps.Copy(staged.fields, fields)
	return staged.fields, nil
}

func replaceConnectorCandidate(ctx context.Context, tx *sql.Tx, f connectorForm, v connectorVersion, now time.Time) error {
	if f.version.source != v.source || f.version.state != "staged" {
		return herrors.New(herrors.CodeConflict, "err.stale")
	}
	v.id, v.account, v.sealContext = "version-"+rand.Text(), f.version.account, f.binding.Request
	deadline := time.Unix(f.expires, 0)
	if err := recordConnectorVersion(ctx, tx, v, deadline); err != nil {
		return err
	}
	req := fsm.Request{ID: f.binding.Request, Event: "correct", Actor: actorOf(ctx), At: now, DeadlineLimit: deadline}
	if err := credentialBindingMachine.Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
		return connectorFormWrite(tx.ExecContext(ctx, `UPDATE connector_bindings SET candidate_version=?2
			WHERE request=?1 AND candidate_version=?3`, req.ID, v.id, f.version.id))
	}); err != nil {
		return fmt.Errorf("replace staged credential: %w", err)
	}
	req.DeadlineLimit = time.Time{}
	return discardConnectorVersion(ctx, tx, f.version.id, req)
}
