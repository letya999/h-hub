package svc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

type remoteOAuthRequired struct{ details ev1.RemoteOAuth }

func (*remoteOAuthRequired) Error() string { return "remote MCP requires OAuth" }

var errRemoteAuthentication = errors.New("remote MCP authentication metadata unavailable or outside the reviewed origin")

type remoteOAuthProbe struct {
	client *http.Client
	once   sync.Once
	result error
}

func (*remoteOAuthProbe) TokenSource(context.Context) (oauth2.TokenSource, error) { return nil, nil }

func (p *remoteOAuthProbe) Authorize(ctx context.Context, req *http.Request, resp *http.Response) error {
	defer resp.Body.Close() //nolint:errcheck // discard unauthenticated responses
	if resp.StatusCode != http.StatusUnauthorized {
		return errRemoteAuthentication
	}
	p.once.Do(func() { p.result = discoverRemoteOAuth(ctx, p.client, req.URL, resp.Header) })
	return p.result
}

func discoverRemoteOAuth(ctx context.Context, client *http.Client, endpoint *url.URL, headers http.Header) error {
	challenges, err := oauthex.ParseWWWAuthenticate(headers.Values("WWW-Authenticate"))
	if err != nil {
		return errRemoteAuthentication
	}
	var metadataURL string
	var scopes []string
	for _, challenge := range challenges {
		if challenge.Scheme == "bearer" {
			metadataURL = challenge.Params["resource_metadata"]
			scopes = strings.Fields(challenge.Params["scope"])
			break
		}
	}
	resource, err := remoteResourceMetadata(ctx, client, endpoint, metadataURL)
	if err != nil {
		return err
	}
	if len(scopes) == 0 {
		scopes = resource.ScopesSupported
	}
	issuer := ""
	for _, candidate := range resource.AuthorizationServers {
		if sameOAuthOrigin(endpoint, candidate) {
			issuer = candidate
			break
		}
	}
	return remoteIssuerMetadata(ctx, client, endpoint, issuer, scopes)
}

func remoteResourceMetadata(ctx context.Context, client *http.Client, endpoint *url.URL, explicit string) (*oauthex.ProtectedResourceMetadata, error) {
	for _, address := range remoteMetadataURLs(endpoint, explicit) {
		if !sameOAuthOrigin(endpoint, address) {
			return nil, errRemoteAuthentication
		}
		raw, err := download(ctx, client, address, nil)
		if errors.Is(err, upstreamStatus(http.StatusNotFound)) {
			continue
		}
		var prm oauthex.ProtectedResourceMetadata
		if err != nil || json.Unmarshal(raw, &prm) != nil || prm.Resource != endpoint.String() ||
			prm.DPOPBoundAccessTokensRequired || !slices.Contains(prm.BearerMethodsSupported, "header") && len(prm.BearerMethodsSupported) != 0 {
			return nil, errRemoteAuthentication
		}
		return &prm, nil
	}
	return nil, errRemoteAuthentication
}

func remoteMetadataURLs(endpoint *url.URL, explicit string) []string {
	const wellKnown = "/.well-known/oauth-protected-resource"
	origin := url.URL{Scheme: endpoint.Scheme, Host: endpoint.Host}
	if explicit == "" {
		return []string{origin.String() + wellKnown + endpoint.EscapedPath(), origin.String() + wellKnown}
	}
	if strings.HasPrefix(explicit, "/") && !strings.HasPrefix(explicit, "//") {
		explicit = origin.String() + explicit
	}
	return []string{explicit}
}

func remoteIssuerMetadata(ctx context.Context, client *http.Client, endpoint *url.URL, issuer string, scopes []string) error {
	if issuer == "" {
		return errRemoteAuthentication
	}
	meta, err := auth.GetAuthServerMetadata(ctx, issuer, client)
	if err != nil || meta == nil || !slices.Contains(meta.CodeChallengeMethodsSupported, "S256") {
		return errRemoteAuthentication
	}
	profile := ev1.RemoteOAuth{Resource: endpoint.String(), Issuer: meta.Issuer,
		Authorization: meta.AuthorizationEndpoint, Token: meta.TokenEndpoint, Registration: meta.RegistrationEndpoint,
		Scopes: scopes, ClientMetadata: meta.ClientIDMetadataDocumentSupported,
		IssuerInCallback: meta.AuthorizationResponseIssParameterSupported}
	if !approvedOAuthProfile(profile) {
		return errRemoteAuthentication
	}
	return &remoteOAuthRequired{profile}
}

func sameOAuthOrigin(endpoint *url.URL, raw string) bool {
	u, err := oauthEndpoint(raw)
	return err == nil && u.Scheme == endpoint.Scheme && strings.EqualFold(u.Host, endpoint.Host)
}

func oauthEndpoint(raw string) (*url.URL, error) {
	if u := cv1.ParseLoopbackOAuthEndpoint(raw); u != nil {
		return u, nil
	}
	return parseRemoteURL(raw)
}

func invalidOAuthScope(scope string) bool {
	return len(scope) == 0 || len(scope) > 128 || strings.ContainsFunc(scope, func(r rune) bool {
		return r < '!' || r > '~' || r == '"' || r == '\\'
	})
}
