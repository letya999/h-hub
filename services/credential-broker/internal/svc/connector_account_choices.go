package svc

import (
	"context"
	"fmt"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/store"
)

func (s connectorFormOps) connectorFormAccounts(ctx context.Context, r cv1.SubmitConnectorFormReq) (cv1.ConnectorFormAccounts, error) {
	out := cv1.ConnectorFormAccounts{Accounts: []cv1.CredentialAccountChoice{}}
	if len(r.Ciphertext) != 0 || r.AccountRef != "" || r.ExternalRef != "" {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	f, err := s.pairedConnectorForm(ctx, r)
	if err != nil {
		return out, err
	}
	if f.state != "open" {
		return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if !f.plan.Valid() || len(f.oauthProfile) != 0 {
		return out, nil
	}
	return s.readConnectorAccountChoices(ctx, f)
}

func (s connectorFormOps) readConnectorAccountChoices(ctx context.Context, f connectorForm) (cv1.ConnectorFormAccounts, error) {
	out := cv1.ConnectorFormAccounts{Accounts: []cv1.CredentialAccountChoice{}}
	b := f.binding
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, (SELECT origin.recipe FROM connector_bindings b
		JOIN connector_forms origin ON origin.request=b.request WHERE b.account=a.id ORDER BY origin.expires_at,origin.request LIMIT 1)
		FROM connector_accounts a JOIN fsm_machines v ON v.kind='credential-version' AND v.id=a.active_version AND v.state='published'
		JOIN fsm_machines f ON f.kind='connector-form' AND f.id=?5 AND f.state='open'
		WHERE a.owner=?1 AND a.space=?2 AND a.provider=?3 AND a.purpose=?4 AND (NOT ?6 OR a.provider_account<>'')
		ORDER BY a.id LIMIT 12`, b.Owner, b.Space, f.plan.Provider, f.plan.Purpose, b.Request, f.definition.AccountProof)
	if err != nil {
		return out, fmt.Errorf("find available credential accounts: %w", err)
	}
	out.Accounts, err = store.CollectRows(rows, out.Accounts, func(row store.RowScanner) (cv1.CredentialAccountChoice, error) {
		var account cv1.CredentialAccountChoice
		if err := row.Scan(&account.Ref, &account.Label); err != nil {
			return account, fmt.Errorf("read account choice: %w", err)
		}
		account.Ref = cv1.CredentialAccountPrefix + account.Ref
		return account, nil
	})
	if err != nil {
		return out, fmt.Errorf("list compatible credential accounts: %w", err)
	}
	return out, nil
}
