package svc

import (
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
)

func TestRemoteCredentialCheckUsesReviewedAccountAndPermissionOperation(t *testing.T) {
	t.Parallel()
	access := &ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: "https://peer.example/mcp"},
		ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "api_key"}}}
	binding := cv1.ConnectorBinding{Request: "req-proof-op", Owner: "owner", Space: "space",
		Recipe: "remote:proof@1", Scope: access.Scope(), Fields: access.Fields()}
	r := ev1.RemoteReq{URL: access.RemoteEndpoint, Authorization: &ev1.RemoteAuthorization{Access: access, Binding: binding, Verify: true}}
	if _, ok := reviewedRemoteAccess(r); ok {
		t.Fatal("the transport admitted verification without an approved check")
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
	if err != nil || calls != 2 || result.Verification != "confirmed" || result.Account != cv1.ProviderAccount("fixture-user") || result.AccountLabel != "fixture-user" {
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

func TestLocalCatalogKeepsReviewedVerification(t *testing.T) {
	t.Parallel()
	const endpoint = "https://fixture.mcp.hhub.invalid/mcp"
	const permission = "tools.read"
	access := ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: endpoint},
		ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "api_key"}},
		Verification:         &ev1.ConnectorVerification{Path: "/permissions", AccountKey: "account", PermissionKey: "permission", Permission: permission}}
	catalog, err := catalogWithReview(ev1.CatalogSources{}, []ev1.DeclaredAccess{{Source: endpoint, Access: access}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := readLocalCatalog(catalog, ev1.CatalogReq{URL: endpoint, Auth: "bearer"}, LocalMCP{endpoint: "/fixture.sock"})
	if err != nil || got.Access == nil || got.Access.Scope() != access.Scope() || !strings.Contains(got.Version, "+access.") {
		t.Fatalf("local catalog dropped the reviewed access policy: %v", err)
	}
}
