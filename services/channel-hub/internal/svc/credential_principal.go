package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	credv1 "github.com/letya999/h-hub/contracts/cred/v1"
)

func registerCredentialPrincipal(ctx context.Context, db *sql.DB, owner, space string, t reqTarget) (credv1.Principal, error) {
	id, err := randomID("cp-")
	if err != nil {
		return "", err
	}
	var principal credv1.Principal
	err = db.QueryRowContext(ctx, `INSERT INTO credential_principals(principal,owner,space,channel,peer)
		VALUES($1,$2,$3,$4,$5) ON CONFLICT(owner,space,channel,peer)
		DO UPDATE SET principal=credential_principals.principal RETURNING principal`, id, owner, space, t.channel, t.external).Scan(&principal)
	if err != nil {
		return "", fmt.Errorf("register verified credential recipient: %w", err)
	}
	return principal, nil
}

func credentialPrincipal(ctx context.Context, db *sql.DB, r inputRow, l linkRow) (credv1.Principal, error) {
	var principal credv1.Principal
	err := db.QueryRowContext(ctx, `SELECT principal FROM credential_principals
		WHERE owner=$1 AND space=$2 AND channel=$3 AND peer=$4`,
		l.owner, l.credentialSpace, r.channel, r.external).Scan(&principal)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read credential recipient: %w", err)
	}
	return principal, nil
}
