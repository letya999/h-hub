package svc

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOCICatalogReturnsPublishedConfigurationFacts(t *testing.T) {
	t.Parallel()
	const data = `{"name":"io.example/storage","version":"1","packages":[{"registryType":"oci",
		"identifier":"ghcr.io/example/storage:1","transport":{"type":"stdio"},
		"packageArguments":[{"type":"named","name":"--mode","value":"stdio"}],
		"runtimeArguments":[{"type":"named","name":"--network","description":"Scope"}],
		"environmentVariables":[{"name":"STORE_KEY","isSecret":true,"isRequired":true,"default":"must-not-leave-catalog"},
			{"name":"STORE_FORMAT","default":"json","choices":["plain","json"]}]}]}`
	for _, provider := range []string{"mcp", "toolhive"} {
		t.Run(provider, func(t *testing.T) {
			t.Parallel()
			assertCatalogConfiguration(t, provider, data)
		})
	}
}

func assertCatalogConfiguration(t *testing.T, provider, data string) {
	t.Helper()
	source := toolhiveRaw + "storage/server.json"
	if provider == "mcp" {
		source = registryVersionURL("io.example/storage", "1")
		data = `{"server":` + data + `,"_meta":{"io.modelcontextprotocol.registry/official":{"status":"active"}}}`
	}
	record, err := parseCatalog(provider, source, []byte(data), "")
	if err != nil || len(record.Configuration) != 4 {
		t.Fatalf("catalog configuration: %+v, %v", record.Configuration, err)
	}
	secret, config := record.Configuration[2], record.Configuration[3]
	if !reflect.DeepEqual(secret, ev1.CatalogFact{Name: "STORE_KEY", Role: "secret", Source: source, Property: "environmentVariables", Required: true}) {
		t.Fatalf("unexpected secret declaration: %+v", secret)
	}
	if !reflect.DeepEqual(config, ev1.CatalogFact{Name: "STORE_FORMAT", Role: "config", Source: source, Property: "environmentVariables",
		Default: new("json"), Choices: []string{"plain", "json"}}) {
		t.Fatalf("unexpected configuration declaration: %+v", config)
	}
}

func TestConnectorReadTokenStaysAtPeer(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.oci-credential-egress.token-at-peer")
	const token, clientID = "fixture-token-value", "fixture-client-id-value"
	access := ev1.ConnectorAccess{Destination: ev1.ConnectorDestination{Kind: ev1.DestinationHTTPRead, Origin: "https://api.example.com", Prefix: "/api", Paths: []string{"/records/*"}, QueryKeys: []string{"limit"}},
		Application: ev1.ConnectorApplication{Headers: map[string]string{"X-Api-Key": "key", "X-Client-Id": "client_id"}}}
	route, ok := access.Route("/api/records/7", false)
	if !access.Valid() || !ok {
		t.Fatal("declared read access was refused")
	}
	if _, ok := access.Route("/api/other/7", false); ok {
		t.Fatal("read outside the declared surface was accepted")
	}
	client := &http.Client{Transport: fixtureTransport(func(req *http.Request) (*http.Response, error) {
		if [3]string{req.URL.String(), req.Header.Get("X-Api-Key"), req.Header.Get("X-Client-Id")} !=
			[3]string{"https://api.example.com/records/7?limit=100", token, clientID} {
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
	testkit.Req(t, "adr.oci-credential-egress.token-at-peer", "adr.credential-application.approved-recipient")
	access := ev1.ConnectorAccess{Destination: ev1.ConnectorDestination{Kind: ev1.DestinationHTTPRead, Origin: "https://api.example.com", Prefix: "/api", Paths: []string{"/records/*"}, QueryKeys: []string{"limit"}},
		Application: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "api_key"}}}
	binding := cv1.ConnectorBinding{Request: "req-reviewed-access", Owner: "owner", Space: "space",
		Recipe: "operator:records@1", Scope: access.Scope(), Fields: access.Fields()}
	base := ev1.ConnectorReadReq{Access: access, Binding: binding, Route: "/api/records/7", Query: "limit=2"}
	if route, _, ok := base.ReviewedRead(); !ok || route != "/records/7" {
		t.Fatal("the approved peer was refused")
	}
	otherPeer, otherRoute, otherQuery := base, base, base
	otherPeer.Access.Destination.Origin = "https://other.example.com"
	otherRoute.Route = "/api/accounts/7"
	otherQuery.Query = "secret=1"
	for _, req := range []ev1.ConnectorReadReq{otherPeer, otherRoute, otherQuery} {
		res, err := (Credentials{}).connectorRead(t.Context(), req)
		refused := herrors.CodeOf(err) == herrors.CodeForbidden && len(res.Body) == 0
		testkit.Deny(t, "adr.oci-credential-egress.token-at-peer", refused)
		testkit.Deny(t, "adr.credential-application.approved-recipient", refused)
	}
}

func TestConnectorReadRefusesIncompatibleAccessBeforeLeasing(t *testing.T) {
	t.Parallel()
	const invariant = "adr.credential-application.typed-access"
	testkit.Req(t, invariant)
	base := ev1.ConnectorAccess{
		Destination:  ev1.ConnectorDestination{Kind: ev1.DestinationHTTPRead, Origin: "https://fixture.example", Paths: []string{"/data"}},
		Application:  ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "token"}},
		Verification: &ev1.ConnectorVerification{Path: "/permission", AccountKey: "account", PermissionKey: "permission", Permission: "tools.read"},
	}
	if !base.CanVerify() {
		t.Fatal("the protected read must be admissible")
	}
	for _, mutate := range []func(*ev1.ConnectorAccess){
		func(a *ev1.ConnectorAccess) { a.Destination.Kind = ev1.DestinationRemoteMCP },
		func(a *ev1.ConnectorAccess) { a.Application.FileFields = "token" },
		func(a *ev1.ConnectorAccess) { a.Destination.CLI = &ev1.FileCommand{} },
		func(a *ev1.ConnectorAccess) {
			a.Application.Basic = &ev1.ConnectorBasic{Username: "user", Password: "password"}
		},
		func(a *ev1.ConnectorAccess) { a.Verification = nil },
		func(a *ev1.ConnectorAccess) { a.Verification = &ev1.ConnectorVerification{ExitZero: true} },
		func(a *ev1.ConnectorAccess) {
			a.Application.Signature = &ev1.ConnectorSignature{Key: "signing_key", KeyID: "fixture"}
			a.Application.Headers = map[string]string{"Signature": "token"}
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
