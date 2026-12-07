package svc

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestRemoteCredentialCheckUsesReviewedAccountAndPermissionOperation(t *testing.T) {
	t.Parallel()
	access := &ev1.ConnectorAccess{Destination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: "https://peer.example/mcp"},
		Application: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "api_key"}}}
	binding := cv1.ConnectorBinding{Request: "req-proof-op", Owner: "owner", Space: "space",
		Recipe: "remote:proof@1", Scope: access.Scope(), Fields: access.Fields()}
	r := ev1.RemoteReq{URL: access.Destination.RemoteEndpoint, Authorization: &ev1.RemoteAuthorization{Access: access, Binding: binding, Verify: true}}
	if _, ok := reviewedRemoteAccess(r); !ok {
		t.Fatal("the transport waited for a provider-specific verification declaration")
	}
	access.Verification = &ev1.ConnectorVerification{Path: "/permissions/read",
		AccountKey: "account", PermissionKey: "permission", Permission: "tools.read",
	}
	r.Authorization.Binding.Scope = access.Scope()
	plan, ok := reviewedRemoteAccess(r)
	if !ok {
		t.Fatal("the reviewed verification operation was refused")
	}
	calls := 0
	client := &http.Client{Transport: fixtureTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != "https://peer.example/permissions/read" || req.Method != http.MethodGet {
			t.Fatal("unexpected verification destination or operation")
		}
		status, body := http.StatusUnauthorized, ""
		if req.Header.Get("Authorization") == "Bearer fixture-token" {
			status, body = http.StatusOK, `{"account":"fixture-user","permission":"tools.read"}`
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	result, err := useAuthorizedRemote(t.Context(), r, client, plan, map[string]string{"api_key": "fixture-token"})
	want := ev1.RemoteResp{Verification: cv1.ConnectorConfirmed, Account: cv1.ProviderAccount("fixture-user"), AccountLabel: "fixture-user"}
	if err != nil || calls != 2 || !reflect.DeepEqual(result, want) {
		t.Fatalf("account and permission were not verified: %d calls, result %s, %v", calls, result.Verification, err)
	}
}

func TestProviderAccountLabelSuppressesCredentialAndUnsafeText(t *testing.T) {
	t.Parallel()
	encoded := base64.StdEncoding.EncodeToString([]byte("fixture-user:fixture-token-value"))
	secrets := []string{"fixture-token-value", encoded}
	for _, account := range []string{"fixture-token-value", "try-fixture-token-value-again", encoded, "account\u202e", strings.Repeat("x", 97)} {
		if providerAccountLabel(account, secrets) != "" {
			t.Fatal("credential or unsafe provider text escaped the account projection")
		}
	}
}

func TestLocalCatalogDerivesBearerAccessWithoutADeclaration(t *testing.T) {
	t.Parallel()
	const endpoint = "https://fixture.mcp.hhub.invalid/mcp"
	got, err := readLocalCatalog(ev1.CatalogReq{URL: endpoint, Auth: "bearer"}, LocalMCP{endpoint: "/fixture.sock"})
	want := &ev1.ConnectorAccess{
		Destination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: endpoint},
		Application: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "api_key"}},
	}
	if err != nil || !reflect.DeepEqual(got.Access, want) {
		t.Fatalf("local catalog did not derive bearer access: %+v, %v", got, err)
	}
}

// A provider that publishes no permission endpoint still proves the
// credential: the reviewed call is refused without it and accepted with it.
// That is the authenticated rung, the least rung that activates a connection.
func TestRemoteMCPWithoutAPermissionEndpointReachesTheAuthenticatedRung(t *testing.T) {
	t.Parallel()
	const secret = "fixture-provider-token"
	r, plan := bearerRemoteFixture(t)
	client := remoteCredentialClient(t, fixtureRemoteReader(secret), r.URL,
		http.Header{"Authorization": {"Bearer " + secret}}, http.StatusOK)
	out, err := useAuthorizedRemote(t.Context(), r, client, plan, map[string]string{"api_key": secret})
	if err != nil || !reflect.DeepEqual(out, ev1.RemoteResp{Verification: cv1.ConnectorAuthenticated}) {
		t.Fatalf("the credential did not reach the authenticated rung: %q, %v", out.Verification, err)
	}
}

// An endpoint that answers without any credential proves nothing, so the
// credential must not be treated as verified there.
func TestRemoteMCPThatAnswersAnonymouslyNeedsReview(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.verification-ladder.graded-proof")
	r, plan := bearerRemoteFixture(t)
	client := openRemotePeerClient(t, fixtureRemoteReader("open"))
	out, err := useAuthorizedRemote(t.Context(), r, client, plan, map[string]string{"api_key": "fixture-token"})
	testkit.Deny(t, "adr.verification-ladder.graded-proof", err == nil && out.Verification == cv1.ConnectorReviewRequired)
}

func bearerRemoteFixture(t *testing.T) (ev1.RemoteReq, ev1.ConnectorAccess) {
	t.Helper()
	access := &ev1.ConnectorAccess{
		Destination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: "https://api.githubcopilot.com/mcp"},
		Application: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "api_key"}}}
	binding := cv1.ConnectorBinding{Request: "req-rung-proof", Owner: "owner", Space: "space",
		Recipe: "remote:provider@1", Scope: access.Scope(), Fields: access.Fields()}
	r := ev1.RemoteReq{URL: access.Destination.RemoteEndpoint,
		Authorization: &ev1.RemoteAuthorization{Access: access, Binding: binding, Verify: true}}
	plan, ok := reviewedRemoteAccess(r)
	if !ok {
		t.Fatal("a provider that publishes no permission endpoint was refused before any call")
	}
	return r, plan
}

func openRemotePeerClient(t *testing.T, server *mcp.Server) *http.Client {
	t.Helper()
	peer := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	t.Cleanup(peer.Close)
	actual, err := url.Parse(peer.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Timeout: 3 * time.Second, Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host, r.Host = actual.Scheme, actual.Host, actual.Host
		return peer.Client().Transport.RoundTrip(r)
	})}
}
