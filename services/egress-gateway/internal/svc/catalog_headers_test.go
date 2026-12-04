package svc

import (
	"fmt"
	"net/http"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestCatalogRemoteCredentialHeadersAreBoundToPublishedEndpoint(t *testing.T) {
	t.Parallel()
	const published = `[
		{"name":"Authorization","value":"Bearer {access_token}","variables":{"access_token":{"isSecret":true,"isRequired":true}}},
		{"name":"Api-Key","isSecret":true,"isRequired":true}
	]`
	entry, err := parseCatalogRemoteCredentials(published)
	if err != nil || entry.Access == nil || entry.Access.RemoteEndpoint != entry.RemoteURL ||
		entry.Access.Fields() != "Api-Key,access_token" {
		t.Fatalf("catalog secret fields were not retained at the reviewed endpoint: %v", err)
	}
	if _, ok := entry.Access.Route("", true); ok {
		t.Fatal("remote MCP credentials could be reused through a REST verification route")
	}
	draft, err := thv1.DraftCatalogRecipe(entry, ev1.Image{})
	if err != nil || !draft.Compatible() || len(draft.CredentialFieldIDs()) != 2 {
		t.Fatalf("declarations were lost before opening the credential form: %v", err)
	}
}

func TestCatalogRemoteRejectsUnreviewedHeaderMaterial(t *testing.T) {
	t.Parallel()
	for _, headers := range []string{
		`[{"name":"Authorization","isSecret":true,"isRequired":true,"value":"Bearer unreviewed"}]`,
		`[{"name":"Host","isSecret":true,"isRequired":true}]`,
		`[{"name":"Mcp-Session-Id","isSecret":true,"isRequired":true}]`,
		`[{"name":"Connection","isSecret":true,"isRequired":true}]`,
		`[{"name":"X-Key","isSecret":true,"isRequired":true,"default":"default-key"}]`,
		`[{"name":"X-Key","isSecret":true,"isRequired":true},{"name":"x-key","isSecret":true,"isRequired":true}]`,
	} {
		if _, err := parseCatalogRemoteCredentials(headers); err == nil {
			t.Fatal("unsupported catalog credential slipped into a draft")
		}
	}
}

func parseCatalogRemoteCredentials(headers string) (ev1.CatalogRecord, error) {
	const url = toolhiveRaw + "analytics/server.json"
	raw := fmt.Sprintf(`{"name":"io.example/analytics","version":"1","remotes":[
		{"type":"streamable-http","url":"https://analytics.example/mcp","headers":%s}]}`, headers)
	return (CatalogRecipes{}).parseCatalog("toolhive", url, []byte(raw), "")
}

func TestExplicitRemoteCredentialsKeepSeparateRecipeIdentity(t *testing.T) {
	t.Parallel()
	c := CatalogRecipes{}
	r := ev1.CatalogReq{URL: "https://fixture.example/mcp"}
	automatic, err := c.readCatalog(t.Context(), r)
	if err != nil || automatic.Access != nil {
		t.Fatalf("automatic discovery changed: %v", err)
	}
	seen := map[string]bool{automatic.Name: true}
	for auth, fields := range map[string]string{"bearer": "api_key", "basic": "password,username"} {
		r.Auth = auth
		manual, err := c.readCatalog(t.Context(), r)
		if err != nil || seen[manual.Name] || manual.Access == nil || !manual.Access.Valid() || manual.Access.Fields() != fields {
			t.Fatalf("%s has no separate credential binding: %v", auth, err)
		}
		seen[manual.Name] = true
	}
}

func TestCatalogBearerKeepsThePublishedCredentialContract(t *testing.T) {
	t.Parallel()
	withBearer, err := parseCatalogRemoteCredentials(`[{"name":"Authorization","isSecret":true,"isRequired":true}]`)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := catalogCredential(withBearer, "bearer")
	if err != nil || selected.Access != withBearer.Access || selected.Provenance != withBearer.Provenance {
		t.Fatalf("published credential mapping changed: %v", err)
	}
	withHeaderKey, err := parseCatalogRemoteCredentials(`[{"name":"X-Api-Key","isSecret":true,"isRequired":true}]`)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []ev1.CatalogRecord{withHeaderKey, {Image: "ghcr.io/example/clock:1"}} {
		if _, err := catalogCredential(entry, "bearer"); herrors.CodeOf(err) != herrors.CodeInvalid {
			t.Fatalf("unsupported credential contract was accepted: %v", err)
		}
	}
}

func TestCatalogCannotSelectAnInstallationSocket(t *testing.T) {
	t.Parallel()
	const raw = `{"name":"io.example/analytics","version":"1","remotes":[
		{"type":"streamable-http","url":"https://grafana.mcp.hhub.invalid/mcp"}]}`
	if _, err := (CatalogRecipes{}).parseCatalog("toolhive", toolhiveRaw+"analytics/server.json", []byte(raw), ""); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("published entry could select an installation socket: %v", err)
	}
}

func TestRemoteMCPUsesOnlyTheReviewedAPIKeyHeaders(t *testing.T) {
	t.Parallel()
	access := &ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: "https://fixture.example/mcp"},
		ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"Api-Key": "api_key", "Client-Id": "client"}}}
	b := cv1.ConnectorBinding{Request: "req-approved-mcp-key", Owner: "owner", Space: "space",
		Recipe: "remote:fixture@1", Scope: access.Scope(), Fields: access.Fields()}
	req := ev1.RemoteReq{URL: access.RemoteEndpoint, Authorization: &ev1.RemoteAuthorization{Access: access, Binding: b}}
	plan, ok := reviewedRemoteAccess(req)
	if !ok {
		t.Fatal("approved API key binding was refused")
	}
	server := fixtureRemoteReader("test marker")
	const key = "fixture-key-value"
	const clientID = "fixture-client-id"
	client := remoteCredentialClient(t, server, req.URL, http.Header{"Api-Key": {key}, "Client-Id": {clientID}}, http.StatusOK)
	proof, err := useAuthorizedRemote(t.Context(), req, client, plan, map[string]string{"api_key": key, "client": clientID})
	if err != nil || len(proof.Schemas["read"]) == 0 {
		t.Fatalf("approved API key was not verified at the peer: %v", err)
	}
	req.URL += "/other"
	if _, ok := reviewedRemoteAccess(req); ok {
		t.Fatal("request could change the credential recipient")
	}
}
