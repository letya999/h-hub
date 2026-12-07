package svc

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const fixtureOAuthOrigin = "https://connector.example.com"
const fixtureOAuthEndpoint = fixtureOAuthOrigin + "/api/mcp"
const fixtureOAuthMeta = "/.well-known/oauth-protected-resource/api/mcp"

func TestRemoteOAuthUsesOnlyTheReviewedPeerAndDropsReflectedTokens(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.remote-mcp-oauth.approved-peer")
	profile := oauthProviderFixture()
	binding := cv1.ConnectorBinding{Request: "req-bound-connector", Recipe: "remote:provider@1", Owner: "owner", Space: "space", Scope: profile.Scope()}
	req := ev1.RemoteReq{URL: profile.Resource, Authorization: &ev1.RemoteAuthorization{Profile: &profile, Binding: binding}}
	access, ok := reviewedRemoteAccess(req)
	if !ok {
		t.Fatal("exact reviewed profile was refused")
	}
	moved := req
	moved.URL += "/changed"
	_, ok = reviewedRemoteAccess(moved)
	testkit.Deny(t, "adr.remote-mcp-oauth.approved-peer", !ok)
	const secret = "fixture.bearer.token"
	fields := map[string]string{"value": secret}
	server := fixtureRemoteReader(secret)
	client := func(status int) *http.Client {
		return remoteCredentialClient(t, server, req.URL, http.Header{"Authorization": {"Bearer " + secret}}, status)
	}
	probe, err := useAuthorizedRemote(t.Context(), req, client(http.StatusOK), access, fields)
	if err != nil || probe.Inventory == "" {
		t.Fatalf("authorized probe failed: %v", err)
	}
	if _, err := useAuthorizedRemote(t.Context(), req, client(http.StatusUnauthorized), access, fields); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("authorization refusal was not classified: %v", err)
	}
	req.Authorization.Verify, req.Tool, req.Inventory = false, "read", probe.Inventory
	if out, err := useAuthorizedRemote(t.Context(), req, client(http.StatusOK), access, fields); herrors.CodeOf(err) != herrors.CodeInvalid || len(out.Result) != 0 {
		t.Fatalf("reflected credential escaped the transport: %v", err)
	}
}

func TestRemoteOAuthRefusesMixedAccessBeforeLeasing(t *testing.T) {
	t.Parallel()
	const invariant = "adr.credential-application.typed-access"
	testkit.Req(t, invariant)
	profile := oauthProviderFixture()
	binding := cv1.ConnectorBinding{Request: "req-bound-connector", Recipe: "remote:provider@1", Owner: "owner", Space: "space", Scope: profile.Scope()}
	auth := &ev1.RemoteAuthorization{Profile: &profile, Binding: binding, Verify: true}
	if _, ok := reviewedRemoteAccess(ev1.RemoteReq{URL: profile.Resource, Authorization: auth}); !ok {
		t.Fatal("an approved OAuth profile waited for a provider-specific proof declaration")
	}
	access := ev1.OAuthConnectorAccess(profile)
	auth.Access = &access
	_, err := (Credentials{}).remoteAuthorized(t.Context(), ev1.RemoteReq{URL: profile.Resource, Authorization: auth}, nil)
	testkit.Deny(t, invariant, herrors.CodeOf(err) == herrors.CodeForbidden)
}

func fixtureRemoteReader(text string) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "read"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
	})
	return server
}

func remoteCredentialClient(t *testing.T, server *mcp.Server, endpoint string, headers http.Header, status int) *http.Client {
	t.Helper()
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if presentCredentialHeaders(r.Header, headers) == 0 {
			http.Error(w, "credential required", http.StatusUnauthorized)
			return
		}
		for name, values := range headers {
			if !reflect.DeepEqual(r.Header.Values(name), values) {
				t.Errorf("required credential header %s was absent", name)
			}
		}
		if status != http.StatusOK {
			http.Error(w, "refused", status)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(peer.Close)
	actual, err := url.Parse(peer.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Timeout: 3 * time.Second, Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != endpoint {
			t.Error("MCP token left its reviewed endpoint or was not used")
		}
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host, r.Host = actual.Scheme, actual.Host, actual.Host
		return peer.Client().Transport.RoundTrip(r)
	})}
}

func presentCredentialHeaders(actual, expected http.Header) int {
	count := 0
	for name := range expected {
		if actual.Get(name) != "" {
			count++
		}
	}
	return count
}

func TestRemoteMCPDiscoversOAuthWithoutSendingAnyCredential(t *testing.T) {
	t.Parallel()
	client := oauthFixtureClient(t, `Bearer resource_metadata="`+fixtureOAuthMeta+`", scope="data:read"`, fixtureOAuthEndpoint, fixtureOAuthOrigin)
	resp, err := useRemoteHeaders(t.Context(), ev1.RemoteReq{URL: fixtureOAuthEndpoint, DiscoverOAuth: true}, client, nil)
	want := &ev1.RemoteOAuth{Resource: fixtureOAuthEndpoint, Issuer: fixtureOAuthOrigin,
		Authorization: fixtureOAuthOrigin + "/authorize", Token: fixtureOAuthOrigin + "/token",
		Registration: fixtureOAuthOrigin + "/register", Scopes: []string{"data:read"}, IssuerInCallback: true}
	if err != nil || !reflect.DeepEqual(resp.OAuth, want) || resp.Inventory != "" {
		t.Fatalf("unexpected OAuth probe: %+v, %v", resp.OAuth, err)
	}
}

func TestRemoteMCPRejectsUnboundOAuthMetadata(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, challenge, resource, issuer string }{
		{"foreign metadata", `Bearer resource_metadata="https://other.example.com/resource"`, fixtureOAuthEndpoint, fixtureOAuthOrigin},
		{"wrong resource", `Bearer resource_metadata="` + fixtureOAuthMeta + `"`, fixtureOAuthOrigin + "/other", fixtureOAuthOrigin},
		{"foreign issuer", `Bearer resource_metadata="` + fixtureOAuthMeta + `"`, fixtureOAuthEndpoint, "https://other.example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := oauthFixtureClient(t, tc.challenge, tc.resource, tc.issuer)
			resp, err := useRemoteHeaders(t.Context(), ev1.RemoteReq{URL: fixtureOAuthEndpoint, DiscoverOAuth: true}, client, nil)
			if resp.OAuth != nil || err == nil {
				t.Fatalf("unbound OAuth discovery returned %+v, %v", resp.OAuth, err)
			}
		})
	}
}

func oauthFixtureClient(t *testing.T, challenge, resource, issuer string) *http.Client {
	t.Helper()
	return &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
		t.Helper()
		if r.URL.Host != "connector.example.com" || r.Header.Get("Authorization") != "" {
			t.Errorf("OAuth request escaped origin or used a credential")
		}
		headers := http.Header{"Content-Type": {"application/json"}}
		status, body := http.StatusOK, "{}"
		switch r.URL.Path {
		case "/api/mcp":
			headers.Set("WWW-Authenticate", challenge)
			status = http.StatusUnauthorized
		case fixtureOAuthMeta:
			body = `{"resource":"` + resource + `","authorization_servers":["` + issuer + `"],"scopes_supported":["data:write"]}`
		case "/.well-known/oauth-authorization-server":
			body = `{"issuer":"` + fixtureOAuthOrigin + `","authorization_endpoint":"` + fixtureOAuthOrigin + `/authorize",` +
				`"token_endpoint":"` + fixtureOAuthOrigin + `/token","registration_endpoint":"` + fixtureOAuthOrigin + `/register",` +
				`"code_challenge_methods_supported":["S256"],"authorization_response_iss_parameter_supported":true}`
		default:
			t.Errorf("unexpected OAuth request path %q", r.URL.Path)
			status = http.StatusNotFound
		}
		return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
}
