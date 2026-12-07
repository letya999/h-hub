package oauthprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

func Grant(ctx context.Context, client *http.Client, r ev1.OAuthProviderReq, secret string) (ev1.OAuthProviderResp, error) {
	var out ev1.OAuthProviderResp
	// The callback code and refresh token may only be sent to the exact configured peer.
	clientCopy := *client
	clientCopy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	switch r.Action {
	case "device-start", "device-poll":
		return oauthDeviceGrant(ctx, &clientCopy, r, secret)
	case "register":
		return prepareOAuthClient(ctx, &clientCopy, r)
	}
	form, err := r.GrantForm()
	if err != nil {
		return out, fmt.Errorf("prepare OAuth token request: %w", err)
	}
	if (r.Profile.ClientSecretRef == "") != (secret == "") {
		return out, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	out.Token, err = exchangeOAuthGrant(ctx, &clientCopy, r, form, secret)
	return out, err
}

func prepareOAuthClient(ctx context.Context, client *http.Client, r ev1.OAuthProviderReq) (ev1.OAuthProviderResp, error) {
	id, err := r.RegisteredClient()
	if err == nil && id == "" {
		id, err = registerOAuthClient(ctx, client, r)
	}
	return ev1.OAuthProviderResp{ClientID: id}, err
}

func registerOAuthClient(ctx context.Context, client *http.Client, r ev1.OAuthProviderReq) (string, error) {
	metadata := &oauthex.ClientRegistrationMetadata{ClientName: "h-hub", RedirectURIs: []string{r.Callback},
		TokenEndpointAuthMethod: "none", ResponseTypes: []string{"code"},
		GrantTypes: []string{"authorization_code", "refresh_token"}, Scope: strings.Join(r.Profile.Scopes, " ")}
	registered, err := oauthex.RegisterClient(ctx, r.Profile.Registration, metadata, client)
	if err != nil {
		return "", herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	if !ev1.ValidOAuthValue(registered.ClientID) || registered.ClientSecret != "" ||
		registered.TokenEndpointAuthMethod != "none" || !slices.Equal(registered.RedirectURIs, metadata.RedirectURIs) {
		return "", herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return registered.ClientID, nil
}

func exchangeOAuthGrant(ctx context.Context, client *http.Client, grant ev1.OAuthProviderReq, form url.Values, secret string) (*ev1.OAuthToken, error) {
	raw, status, err := postOAuthGrant(ctx, client, grant.Profile.Token, form, []string{grant.ClientID, secret})
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	if status != http.StatusOK {
		return nil, oauthGrantRefusal(status)
	}
	token, err := decodeOAuthToken(raw, grant.Profile.Scopes)
	if err != nil {
		return nil, err
	}
	if grant.Action == "exchange" && grant.Profile.JWKS != "" {
		token.Subject, err = verifyOIDCToken(ctx, client, grant, *token)
		if err != nil {
			return nil, err
		}
	}
	token.IDToken = ""
	return token, nil
}

func oauthGrantRefusal(status int) error {
	switch status {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
		return herrors.New(herrors.CodeForbidden, "err.tool-denied")
	default:
		return herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
}

func decodeOAuthToken(raw []byte, scopes []string) (*ev1.OAuthToken, error) {
	var token ev1.OAuthToken
	if json.Unmarshal(raw, &token) != nil || !token.ValidFor(scopes) {
		return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	token.Subject = ""
	return &token, nil
}
