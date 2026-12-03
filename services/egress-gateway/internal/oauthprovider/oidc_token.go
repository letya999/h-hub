package oauthprovider

import (
	"context"
	"crypto/subtle"
	"net/http"

	"github.com/coreos/go-oidc/v3/oidc"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func verifyOIDCToken(ctx context.Context, client *http.Client, grant ev1.OAuthProviderReq, token ev1.OAuthToken) (string, error) {
	refused := herrors.New(herrors.CodeForbidden, "err.tool-denied")
	if len(token.IDToken) > 16<<10 || !ev1.ValidOAuthValue(grant.Nonce) {
		return "", refused
	}
	ctx = oidc.ClientContext(ctx, client)
	keys := oidc.NewRemoteKeySet(ctx, grant.Profile.JWKS)
	verifier := oidc.NewVerifier(grant.Profile.Issuer, keys, &oidc.Config{ClientID: grant.ClientID})
	id, err := verifier.Verify(ctx, token.IDToken)
	if err != nil || id.Issuer != grant.Profile.Issuer || !ev1.ValidOAuthValue(id.Subject) ||
		subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(grant.Nonce)) != 1 {
		return "", refused
	}
	if !authorizedParty(id, grant.ClientID) || id.AccessTokenHash != "" && id.VerifyAccessToken(token.AccessToken) != nil {
		return "", refused
	}
	return id.Subject, nil
}

func authorizedParty(id *oidc.IDToken, client string) bool {
	var claims struct {
		AuthorizedParty string `json:"azp"`
	}
	return id.Claims(&claims) == nil && (claims.AuthorizedParty == client || len(id.Audience) == 1 && claims.AuthorizedParty == "")
}
