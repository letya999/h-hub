package svc

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCatalogAccessUsesPublishedProfileForAnotherOCI(t *testing.T) {
	t.Parallel()
	const image = "ghcr.io/example/storage:1"
	pin := "ghcr.io/example/storage@sha256:" + strings.Repeat("a", 64)
	data := fmt.Sprintf(`{"name":"io.example/storage","version":"1",
		"packages":[{"registryType":"oci","identifier":%q,"transport":{"type":"stdio"}}],
		"_meta":{"io.modelcontextprotocol.registry/publisher-provided":{"io.hhub/connector-access-v1":{%q:{
			"image":%q,"pin":%q,"tools":["record_read"],
			"access":{"destination":{"kind":"http-read","origin":"https://storage.example.com","paths":["/records/*"]},
				"application":{"environment":{"STORE_CLIENT_ID":"client_id","STORE_KEY":"key"},"headers":{"X-Store-Key":"key","X-Client-Id":"client_id"}}}}}}}}`, image, image, image, pin)
	record, err := (CatalogRecipes{}).parseCatalog("toolhive", toolhiveRaw+"storage/server.json", []byte(data), "")
	if err != nil || record.Access == nil || record.Access.Fields() != "client_id,key" || record.ApprovedPin != pin || ev1.WorkerEnvironment(record.Access) != "STORE_CLIENT_ID,STORE_KEY" {
		t.Fatalf("published access was not retained for recipe review: %v", err)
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
