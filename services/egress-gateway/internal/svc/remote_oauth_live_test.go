//go:build hhublive

package svc

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

func TestLivePostmanRemoteMCPReportsOAuth(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	const link = "https://mcp.postman.com/minimal"
	record, err := (CatalogRecipes{Sources: publishedCatalogFixture}).readCatalog(ctx, ev1.CatalogReq{URL: link})
	if err != nil || record.RemoteURL != link {
		t.Fatalf("resolve the exact Postman MCP endpoint: %+v, %v", record, err)
	}
	resp, err := (Credentials{}).remoteMCP(ctx, ev1.RemoteReq{URL: record.RemoteURL, DiscoverOAuth: true})
	if err != nil || resp.OAuth == nil || resp.OAuth.Resource != record.RemoteURL ||
		resp.OAuth.Issuer != "https://mcp.postman.com" || resp.OAuth.Registration == "" {
		t.Fatalf("Postman MCP discovery: %+v, %v", resp.OAuth, err)
	}
}

func TestLivePostmanCatalogCanRequestAnAPIKey(t *testing.T) {
	t.Parallel()
	const link = toolhiveWeb + "tree/main/registries/official/servers/postman-remote"
	record, err := (CatalogRecipes{Sources: publishedCatalogFixture}).readCatalog(t.Context(), ev1.CatalogReq{URL: link, Auth: "bearer"})
	if err != nil || record.RemoteURL != "https://mcp.postman.com/minimal" ||
		record.Provenance != toolhiveRawRoot+"official/servers/postman-remote/server.json" {
		t.Fatalf("resolve Postman catalog with a Bearer key: %+v, %v", record, err)
	}
	recipe, err := thv1.DraftCatalogRecipe(record, ev1.Image{})
	if err != nil || recipe.Access() == nil || recipe.Access().Fields() != "api_key" ||
		recipe.Access().Destination.RemoteEndpoint != record.RemoteURL || recipe.OAuth() != nil {
		t.Fatalf("Postman catalog did not produce a protected key form binding: %v", err)
	}
}

func TestLiveOfficialPostmanCatalogOffersPublishedAddresses(t *testing.T) {
	t.Parallel()
	const link = registryServers + "com.postman%2Fpostman-mcp-server/versions/latest"
	const selected = "https://mcp.eu.postman.com/minimal"
	catalog := CatalogRecipes{Sources: publishedCatalogFixture}
	record, err := catalog.readCatalog(t.Context(), ev1.CatalogReq{URL: link})
	if err != nil || len(record.Endpoints) < 2 || !slices.Contains(record.Endpoints, selected) ||
		!strings.HasPrefix(record.Provenance, registryServers) || strings.HasSuffix(record.Provenance, "/latest") {
		t.Fatalf("official entry did not offer the published endpoints: %+v, %v", record, err)
	}
	record, err = catalog.readCatalog(t.Context(), ev1.CatalogReq{URL: link, Endpoint: selected, Auth: "bearer"})
	if err != nil || record.RemoteURL != selected || record.Access == nil || record.Access.Destination.RemoteEndpoint != selected {
		t.Fatalf("selected address did not retain the published key binding: %+v, %v", record, err)
	}
}
