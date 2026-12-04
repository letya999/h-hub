package svc

import (
	"crypto/ed25519"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func loadCatalogRecipes(raw []byte) (CatalogRecipes, error) {
	declared, err := ev1.ParseDeclaredAccess(raw)
	if err != nil {
		return CatalogRecipes{}, fmt.Errorf("decode access fixture: %w", err)
	}
	return catalogWithReview(publishedCatalogFixture, declared)
}

func githubAccessFixture(t *testing.T) (CatalogRecipes, catalogAccess) {
	t.Helper()
	raw, err := os.ReadFile("testdata/github-access.yaml")
	if err != nil {
		t.Fatal(err)
	}
	set, err := loadCatalogRecipes(raw)
	if err != nil {
		t.Fatal(err)
	}
	return set, set.references["ghcr.io/github/github-mcp-server:v2.3.0"]
}

func TestCatalogGatewayRefusesUnboundReviewedAccess(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-recipe-source.reviewed-pin")
	pub, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	_, profile := githubAccessFixture(t)
	base := ev1.CatalogReq{URL: "https://example.com/mcp", Reviewed: []ev1.DeclaredAccess{ev1.DeclaredAccess(profile)}}
	signed, expired := base, base
	if err := signed.SignReview(signer, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := expired.SignReview(signer, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	creds := Credentials{Reviewer: pub}
	if out, err := creds.readCatalog(t.Context(), signed); err != nil || out.RemoteURL != base.URL {
		t.Fatalf("reviewed declaration failed: %v", err)
	}
	changedURL, changedPin := signed, signed
	changedURL.URL = "https://other.example.com/mcp"
	changedPin.Reviewed = []ev1.DeclaredAccess{ev1.DeclaredAccess(profile)}
	changedPin.Reviewed[0].Pin = "changed"
	for _, req := range []ev1.CatalogReq{base, expired, changedURL, changedPin} {
		_, err := creds.readCatalog(t.Context(), req)
		testkit.Deny(t, "adr.connector-recipe-source.reviewed-pin", herrors.CodeOf(err) == herrors.CodeForbidden)
	}
}

func TestDeclaredRemoteAccessRequiresTheExactEndpoint(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-recipe-source.reviewed-pin")
	const endpoint = "https://example.com/team/mcp"
	access := ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: endpoint},
		ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "api_key"}, FixedHeaders: map[string]bool{"X-Mcp-Readonly": true}}}
	catalog, err := catalogWithReview(ev1.CatalogSources{}, []ev1.DeclaredAccess{{Source: endpoint, Access: access}})
	if err != nil {
		t.Fatal(err)
	}
	base := remoteCatalogRecord(endpoint)
	approved, err := catalog.applyRemoteAccess(ev1.CatalogReq{URL: endpoint}, base)
	if err != nil || approved.Access == nil || approved.Version == base.Version || approved.Access.Scope() != access.Scope() {
		t.Fatalf("remote access lost its exact declaration: %+v, %v", approved.Access, err)
	}
	headers, _, err := connectorCredentialHeaders(*approved.Access, map[string]string{"api_key": "synthetic-proof"})
	if err != nil || headers.Get("X-Mcp-Readonly") != "true" || headers.Get("Authorization") != "Bearer synthetic-proof" {
		t.Fatalf("credential delivery omitted the declared header: %v", err)
	}
	wrong := remoteCatalogRecord(endpoint + "/alternate")
	undeclared, err := catalog.applyRemoteAccess(ev1.CatalogReq{URL: wrong.RemoteURL}, wrong)
	testkit.Deny(t, "adr.connector-recipe-source.reviewed-pin", err == nil && undeclared.Access == nil)
	_, err = catalog.applyRemoteAccess(ev1.CatalogReq{URL: endpoint, Auth: "basic"}, base)
	testkit.Deny(t, "adr.connector-recipe-source.reviewed-pin", herrors.CodeOf(err) == herrors.CodeInvalid)
	access.FixedHeaders["Authorization"] = true
	if access.Valid() {
		t.Fatal("fixed header can replace the credential")
	}
}

func TestReviewedCatalogAccessIsSelectedByImage(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-recipe-source.reviewed-pin")
	set, profile := githubAccessFixture(t)
	inputs := append([]string{profile.Image, strings.TrimPrefix(profile.Image, "ghcr.io/")}, profile.Aliases...)
	for _, identifier := range inputs {
		pack := fmt.Sprintf(`{"registryType":"oci","identifier":%q,"registryBaseURL":"https://ghcr.io","transport":{"type":"stdio"},
			"environmentVariables":[{"name":"GITHUB_PERSONAL_ACCESS_TOKEN","isSecret":true,"isRequired":true}]}`, identifier)
		data := `{"name":"io.example/renamed","version":"1","packages":[` + pack + `]}`
		endpoint := toolhiveRaw + "renamed/server.json"
		if missing, err := (CatalogRecipes{}).parseCatalog("toolhive", endpoint, []byte(data), ""); err == nil || missing.Access != nil {
			t.Fatal("unconfigured OCI inherited a provider-specific access profile")
		}
		record, err := set.parseCatalog("toolhive", endpoint, []byte(data), "")
		if err != nil || record.Access == nil || record.ApprovedPin != profile.Pin {
			t.Fatalf("reviewed image was unavailable for catalog identifier %q: %v", identifier, err)
		}
		if record.Version != "v2.3.0+hhub.1" {
			t.Fatalf("updated access policy must have a distinct review: %s", record.Version)
		}
	}
}

func TestInstalledCatalogAccessRejectsConflictingAliasesAndUnknownFields(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/github-access.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{string(raw) + "\n" + string(raw), string(raw) + "\n  unexpected: true",
		strings.ReplaceAll(string(raw), "aliases: [", "aliases: [ghcr.io/other/image:1, ")} {
		if _, err := loadCatalogRecipes([]byte(bad)); err == nil {
			t.Fatal("invalid site access recipe was loaded")
		}
	}
}

func TestCatalogAccessUsesDeclaredProfileForAnotherOCI(t *testing.T) {
	t.Parallel()
	const image = "ghcr.io/example/storage:1"
	pin := "ghcr.io/example/storage@sha256:" + strings.Repeat("a", 64)
	data := fmt.Sprintf(`{"name":"io.example/storage","version":"1",
		"packages":[{"registryType":"oci","identifier":%q,"transport":{"type":"stdio"}}],
		"_meta":{"io.modelcontextprotocol.registry/publisher-provided":{"io.hhub/connector-access-v1":{%q:{
			"image":%q,"pin":%q,"peer_env":"STORE_CLIENT_ID,STORE_KEY","tools":["record_read"],
			"access":{"destination":{"kind":"http-read","origin":"https://storage.example.com","paths":["/records/*"]},
				"application":{"headers":{"X-Store-Key":"key","X-Client-Id":"client_id"}}}}}}}}`, image, image, image, pin)
	record, err := (CatalogRecipes{}).parseCatalog("toolhive", toolhiveRaw+"storage/server.json", []byte(data), "")
	if err != nil || record.Access == nil || record.Access.Fields() != "client_id,key" || record.ApprovedPin != pin || record.PeerEnv != "STORE_CLIENT_ID,STORE_KEY" {
		t.Fatalf("declared access was not retained: %v", err)
	}
}

func TestConnectorReadTokenStaysAtPeer(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.oci-credential-egress.token-at-peer")
	const token, clientID = "fixture-token-value", "fixture-client-id-value"
	access := ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationHTTPRead, Origin: "https://api.example.com", Prefix: "/api", Paths: []string{"/records/*"}, QueryKeys: []string{"limit"}},
		ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"X-Api-Key": "key", "X-Client-Id": "client_id"}}}
	route, ok := access.Route("/api/records/7", false)
	if !access.Valid() || !ok {
		t.Fatal("declared read access was refused")
	}
	if _, ok := access.Route("/api/other/7", false); ok {
		t.Fatal("read outside the declared surface was accepted")
	}
	client := &http.Client{Transport: fixtureTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != "https://api.example.com/records/7?limit=100" ||
			req.Header.Get("X-Api-Key") != token || req.Header.Get("X-Client-Id") != clientID {
			t.Error("did not bind the headers to the declared API request")
		}
		return &http.Response{StatusCode: http.StatusOK,
			Body: io.NopCloser(strings.NewReader(`{"id":7,"text":"fixture-token-value fixture-client-id-value"}`))}, nil
	})}
	res, err := readReviewedAccess(t.Context(), client, access, connectorRead{route: route, query: "limit=100"}, map[string]string{"key": token, "client_id": clientID})
	if err != nil || res.Status != http.StatusOK || !strings.Contains(string(res.Body), `"id":7`) {
		t.Fatalf("declared read failed: %v", err)
	}
	testkit.Deny(t, "adr.oci-credential-egress.token-at-peer", !strings.Contains(string(res.Body), token) && !strings.Contains(string(res.Body), clientID))
}

func TestConnectorReadRefusesAChangedPeerBeforeLeasing(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.oci-credential-egress.token-at-peer")
	access := ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationHTTPRead, Origin: "https://api.example.com", Prefix: "/api", Paths: []string{"/records/*"}, QueryKeys: []string{"limit"}},
		ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "api_key"}}}
	binding := cv1.ConnectorBinding{Request: "req-reviewed-access", Owner: "owner", Space: "space",
		Recipe: "operator:records@1", Scope: access.Scope(), Fields: access.Fields()}
	base := ev1.ConnectorReadReq{Access: access, Binding: binding, Route: "/api/records/7", Query: "limit=2"}
	if route, _, ok := base.ReviewedRead(); !ok || route != "/records/7" {
		t.Fatal("the approved peer was refused")
	}
	otherPeer, otherRoute, otherQuery := base, base, base
	otherPeer.Access.Origin = "https://other.example.com"
	otherRoute.Route = "/api/accounts/7"
	otherQuery.Query = "secret=1"
	for _, req := range []ev1.ConnectorReadReq{otherPeer, otherRoute, otherQuery} {
		res, err := (Credentials{}).connectorRead(t.Context(), req)
		testkit.Deny(t, "adr.oci-credential-egress.token-at-peer", herrors.CodeOf(err) == herrors.CodeForbidden && len(res.Body) == 0)
	}
}

func TestConnectorReadRefusesIncompatibleAccessBeforeLeasing(t *testing.T) {
	t.Parallel()
	const invariant = "adr.credential-application.typed-access"
	testkit.Req(t, invariant)
	base := ev1.ConnectorAccess{
		ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationHTTPRead, Origin: "https://fixture.example", Paths: []string{"/data"}},
		ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "token"}},
		Verification:         &ev1.ConnectorVerification{Path: "/permission", AccountKey: "account", PermissionKey: "permission", Permission: "tools.read"},
	}
	if !base.CanVerify() {
		t.Fatal("the protected read must be admissible")
	}
	for _, mutate := range []func(*ev1.ConnectorAccess){
		func(a *ev1.ConnectorAccess) { a.Kind = ev1.DestinationRemoteMCP },
		func(a *ev1.ConnectorAccess) { a.FileFields = "token" },
		func(a *ev1.ConnectorAccess) { a.CLI = &ev1.FileCommand{} },
		func(a *ev1.ConnectorAccess) { a.Basic = &ev1.ConnectorBasic{Username: "user", Password: "password"} },
		func(a *ev1.ConnectorAccess) { a.Verification = nil },
		func(a *ev1.ConnectorAccess) { a.Verification = &ev1.ConnectorVerification{ExitZero: true} },
		func(a *ev1.ConnectorAccess) {
			a.Signature = &ev1.ConnectorSignature{Key: "signing_key", KeyID: "fixture"}
			a.Headers = map[string]string{"Signature": "token"}
		},
	} {
		access := base
		mutate(&access)
		binding := cv1.ConnectorBinding{Request: "request-typed-access", Owner: "owner", Space: "space",
			Recipe: "operator:fixture@1", Scope: access.Scope(), Fields: access.Fields()}
		out, err := (Credentials{}).connectorRead(t.Context(), ev1.ConnectorReadReq{Access: access, Binding: binding, Verify: true})
		testkit.Deny(t, invariant, herrors.CodeOf(err) == herrors.CodeForbidden && len(out.Body) == 0)
	}
}
