package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

func encodeBindingPlan(plan cv1.ConnectorBindingPlan) (string, error) {
	if plan == (cv1.ConnectorBindingPlan{}) {
		return "", nil
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		return "", fmt.Errorf("encode credential binding plan: %w", err)
	}
	return string(raw), nil
}

func decodeBindingPlan(raw string, out *cv1.ConnectorBindingPlan) error {
	if raw == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(raw), out); err != nil || !out.Valid() {
		return herrors.New(herrors.CodeConflict, "err.stale")
	}
	return nil
}

func (s connectorFormOps) submitLinkedConnectorAccount(ctx context.Context, f connectorForm, r cv1.SubmitConnectorFormReq) (cv1.ConnectorFormState, error) {
	account := cv1.ConnectorAccountID(r.AccountRef)
	if account == "" || !f.plan.Valid() || len(r.Ciphertext) != 0 || len(f.oauthProfile) != 0 || r.ExternalRef != "" {
		return cv1.ConnectorFormState{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	err := store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error {
		return submitConnectorIntake(ctx, tx, f, s.deps.Now(), func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
			return linkConnectorAccount(ctx, tx, f, account)
		})
	})
	if err != nil && herrors.CodeOf(err) != herrors.CodeConflict {
		return cv1.ConnectorFormState{}, fmt.Errorf("bind selected credential account: %w", err)
	}
	return s.connectorFormState(ctx, f.binding)
}

func linkConnectorAccount(ctx context.Context, tx *sql.Tx, f connectorForm, account string) error {
	v := connectorVersion{account: account}
	b := f.binding
	err := tx.QueryRowContext(ctx, `SELECT a.active_version FROM connector_accounts a
		JOIN fsm_machines m ON m.kind='credential-version' AND m.id=a.active_version AND m.state='published'
		WHERE a.id=?1 AND a.owner=?2 AND a.space=?3 AND a.provider=?4 AND a.purpose=?5 AND (NOT ?6 OR a.provider_account<>'')`,
		account, b.Owner, b.Space, f.plan.Provider, f.plan.Purpose, f.definition.AccountProof).Scan(&v.id)
	if errors.Is(err, sql.ErrNoRows) {
		return herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if err != nil {
		return fmt.Errorf("find compatible credential account: %w", err)
	}
	return stageConnectorBinding(ctx, tx, f, v)
}
