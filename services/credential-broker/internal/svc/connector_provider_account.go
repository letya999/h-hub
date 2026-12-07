package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

var providerAccountDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func checkProviderAccount(s connectorFormOps, ctx context.Context, tx *sql.Tx, f connectorForm, r cv1.SettleConnectorFormReq) (bool, error) {
	proof, ok, err := effectiveAccountProof(s, f, r.Account)
	if err != nil || !ok {
		return false, err
	}
	if proof == "" {
		return !f.definition.AccountProof && f.version.providerAccount == "", nil
	}
	if !providerAccountDigest.MatchString(proof) || f.version.providerAccount != "" && proof != f.version.providerAccount {
		return false, nil
	}
	if ok, err := matchesPriorAccount(ctx, tx, f, proof); err != nil || !ok {
		return false, err
	}
	label := r.AccountLabel
	if !cv1.ValidProviderLabel(label) || cv1.ProviderAccount(label) != proof {
		label = ""
	}
	err = connectorFormWrite(tx.ExecContext(ctx, `UPDATE connector_accounts SET provider_account=?2,
		provider_label=COALESCE(NULLIF(?3,''),provider_label)
		WHERE id=?1 AND provider_account IN ('',?2)`, f.version.account, proof, label))
	return err == nil, err
}

func effectiveAccountProof(s connectorFormOps, f connectorForm, proof string) (string, bool, error) {
	if len(f.oauthProfile) == 0 {
		return proof, true, nil
	}
	subject, probe, err := providerSubject(s, f)
	if err != nil || subject == "" {
		return proof, err == nil, err
	}
	return subject, !probe && proof == "" || proof == subject, nil
}

func providerSubject(s connectorFormOps, f connectorForm) (string, bool, error) {
	var profile oauthForm
	if err := json.Unmarshal(f.oauthProfile, &profile); err != nil {
		return "", false, fmt.Errorf("decode account verification profile: %w", err)
	}
	if profile.Profile.JWKS == "" {
		return "", false, nil
	}
	credential, err := (connectorOAuthOps{s}).openOAuthCredential(f)
	if err != nil {
		return "", false, err
	}
	subject := cv1.ProviderAccount(credential.Token.Subject)
	if subject == "" {
		return "", false, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return subject, profile.Profile.VerifyPath != "", nil
}

func matchesPriorAccount(ctx context.Context, tx *sql.Tx, f connectorForm, proof string) (bool, error) {
	if f.definition.PriorAccount == "" {
		return true, nil
	}
	prior, err := readConnectorForm(ctx, tx, f.definition.PriorAccount)
	if herrors.CodeOf(err) == herrors.CodeNotFound {
		return false, nil
	}
	return err == nil && prior.state == "ready" && prior.binding.Owner == f.binding.Owner && prior.binding.Space == f.binding.Space &&
		prior.plan.Valid() && prior.plan.Connector == f.plan.Connector && prior.plan.Provider == f.plan.Provider &&
		prior.version.providerAccount == proof, err
}
