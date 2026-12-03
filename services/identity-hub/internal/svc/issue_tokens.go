package svc

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

type tokenIssuer struct {
	sign idv1.Signer
	kid  string
	pubs map[string]ed25519.PublicKey
	now  func() int64
}

func (i tokenIssuer) handlers() idv1.Handlers {
	return idv1.Handlers{IssueServiceToken: i.issueService, MintRunToken: i.mintRun, ActAs: i.actAs}
}

func (i tokenIssuer) actAs(_ context.Context, r idv1.ActAsReq) (idv1.ActAsResp, error) {
	if r.Owner == "" || r.Aud == "" {
		return idv1.ActAsResp{}, herrors.New(herrors.CodeInvalid, "err.missing-input")
	}
	exp := i.now() + idv1.ServiceTTL
	claims, err := json.Marshal(idv1.OwnerClaims{
		Sub: "operator", Owner: r.Owner, Space: r.Space, Aud: []string{r.Aud}, Exp: exp, Kid: i.kid,
	})
	if err != nil {
		return idv1.ActAsResp{}, fmt.Errorf("owner claims: %w", err)
	}
	tok, err := i.sign("owner", claims)
	if err != nil {
		return idv1.ActAsResp{}, fmt.Errorf("sign owner: %w", err)
	}
	return idv1.ActAsResp{Token: tok, ExpiresAt: exp}, nil
}

func (i tokenIssuer) issueService(_ context.Context, r idv1.IssueServiceTokenReq) (idv1.IssueServiceTokenResp, error) {
	var out idv1.IssueServiceTokenResp
	if err := herrors.Require(r.Sub != "" && r.Aud != "" && r.Nonce != "", "err.invalid-arg"); err != nil {
		return out, err //nolint:wrapcheck // shared error form
	}
	if err := verifyServiceProof(r, i.pubs); err != nil {
		return out, err
	}
	exp := i.now() + idv1.ServiceTTL
	claims, err := json.Marshal(idv1.ServiceClaims{
		Sub: r.Sub, Aud: []string{r.Aud}, Exp: exp, Kid: i.kid,
	})
	if err != nil {
		return out, fmt.Errorf("claims: %w", err)
	}
	tok, err := i.sign("service", claims)
	if err != nil {
		return out, fmt.Errorf("sign: %w", err)
	}
	return idv1.IssueServiceTokenResp{Token: tok, ExpiresAt: exp}, nil
}

// verifyServiceProof authenticates the one signed issuance request.
func verifyServiceProof(r idv1.IssueServiceTokenReq, pubs map[string]ed25519.PublicKey) error {
	pub, ok := pubs[r.Sub]
	if !ok {
		return herrors.New(herrors.CodeForbidden, "err.forbidden").With("sub", r.Sub) //nolint:wrapcheck // shared error form
	}
	proof, err := idv1.ProofBytes(r.Proof)
	if err != nil {
		return fmt.Errorf("decode service proof: %w", err)
	}
	if !ed25519.Verify(pub, idv1.CanonicalProof(r.Sub, r.Aud, r.Nonce), proof) {
		return herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return nil
}

func (i tokenIssuer) mintRun(_ context.Context, r idv1.MintRunTokenReq) (idv1.MintRunTokenResp, error) {
	var out idv1.MintRunTokenResp
	if err := herrors.Require(r.Job != "" && r.Run != "" && r.Space != "" &&
		r.Owner != "" && len(r.Aud) > 0, "err.invalid-arg"); err != nil {
		return out, err //nolint:wrapcheck // shared error form
	}
	exp := i.now() + idv1.ServiceTTL
	claims, err := json.Marshal(idv1.RunClaims{
		Sub: "run:" + r.Run, Job: r.Job, Run: r.Run, Space: r.Space,
		Owner: r.Owner, Digest: r.Digest, Aud: r.Aud, Exp: exp,
		Kid: i.kid, UserTurn: r.UserTurn, Conversation: r.Conversation,
	})
	if err != nil {
		return out, fmt.Errorf("claims: %w", err)
	}
	tok, err := i.sign("run", claims)
	if err != nil {
		return out, fmt.Errorf("sign: %w", err)
	}
	return idv1.MintRunTokenResp{Token: tok, ExpiresAt: exp}, nil
}
