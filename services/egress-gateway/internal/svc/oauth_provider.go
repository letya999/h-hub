package svc

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

var oauthVerifier = regexp.MustCompile(`^[A-Za-z0-9_.~-]{43,128}$`)
var oauthBearer = regexp.MustCompile(`^[A-Za-z0-9._~+/\-]+=*$`)

func (c Credentials) remoteOAuthProvider(ctx context.Context, r ev1.OAuthProviderReq) (ev1.OAuthProviderResp, error) {
	client, err := c.remoteClient(r.Profile.Resource)
	if err != nil {
		return ev1.OAuthProviderResp{}, err
	}
	return useOAuthProvider(ctx, client, r)
}

func useOAuthProvider(ctx context.Context, client *http.Client, r ev1.OAuthProviderReq) (ev1.OAuthProviderResp, error) {
	var out ev1.OAuthProviderResp
	if !approvedOAuthProfile(r.Profile) {
		return out, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	// The callback code and refresh token may only be sent to the exact configured peer.
	clientCopy := *client
	clientCopy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if r.Action == "register" {
		if !ev1.ValidOAuthCallback(r.Callback) || r.Profile.Registration == "" || r.ClientID+r.Code+r.Verifier+r.RefreshToken != "" {
			return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		clientID, err := registerOAuthClient(ctx, &clientCopy, r)
		return ev1.OAuthProviderResp{ClientID: clientID}, err
	}
	form, err := oauthGrantForm(r)
	if err != nil {
		return out, err
	}
	out.Token, err = exchangeOAuthGrant(ctx, &clientCopy, r.Profile, form)
	return out, err
}

func approvedOAuthProfile(p ev1.RemoteOAuth) bool {
	endpoint, err := oauthEndpoint(p.Resource)
	if err != nil || len(p.Scopes) > 32 || slices.ContainsFunc(p.Scopes, invalidOAuthScope) {
		return false
	}
	peers := []string{p.Resource, p.Issuer, p.Authorization, p.Token}
	if p.Registration != "" {
		peers = append(peers, p.Registration)
	}
	return !slices.ContainsFunc(peers, func(peer string) bool { return !sameOAuthOrigin(endpoint, peer) })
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

func oauthGrantForm(r ev1.OAuthProviderReq) (url.Values, error) {
	if !ev1.ValidOAuthValue(r.ClientID) {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	form := url.Values{"client_id": {r.ClientID}, "resource": {r.Profile.Resource}}
	switch r.Action {
	case "exchange":
		if !ev1.ValidOAuthCallback(r.Callback) || !ev1.ValidOAuthValue(r.Code) || !oauthVerifier.MatchString(r.Verifier) || r.RefreshToken != "" {
			return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		form.Set("grant_type", "authorization_code")
		form.Set("redirect_uri", r.Callback)
		form.Set("code", r.Code)
		form.Set("code_verifier", r.Verifier)
	case "refresh":
		if !ev1.ValidOAuthValue(r.RefreshToken) || r.Code+r.Verifier+r.Callback != "" {
			return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		form.Set("grant_type", "refresh_token")
		form.Set("refresh_token", r.RefreshToken)
	default:
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return form, nil
}

func exchangeOAuthGrant(ctx context.Context, client *http.Client, p ev1.RemoteOAuth, form url.Values) (*ev1.OAuthToken, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.Token, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	defer resp.Body.Close() //nolint:errcheck // close the scoped response body
	if resp.StatusCode != http.StatusOK {
		return nil, oauthGrantRefusal(resp.StatusCode)
	}
	const maxTokenResponse = 32 << 10
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenResponse+1))
	var token ev1.OAuthToken
	if err != nil || len(raw) > maxTokenResponse || json.Unmarshal(raw, &token) != nil || !approvedOAuthToken(token, p.Scopes) {
		return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return &token, nil
}

func oauthGrantRefusal(status int) error {
	if status == http.StatusBadRequest || status == http.StatusUnauthorized || status == http.StatusForbidden {
		return herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return herrors.New(herrors.CodeUnavailable, "err.unavailable")
}

func approvedOAuthToken(t ev1.OAuthToken, scopes []string) bool {
	if !strings.EqualFold(t.TokenType, "Bearer") || t.ExpiresIn <= 0 || t.ExpiresIn > 365*86400 ||
		!ev1.ValidOAuthValue(t.AccessToken) || !oauthBearer.MatchString(t.AccessToken) ||
		t.RefreshToken != "" && !ev1.ValidOAuthValue(t.RefreshToken) {
		return false
	}
	granted := strings.Fields(t.Scope)
	return len(granted) <= 32 && !slices.ContainsFunc(granted, func(scope string) bool {
		return invalidOAuthScope(scope) || len(scopes) > 0 && !slices.Contains(scopes, scope)
	})
}
