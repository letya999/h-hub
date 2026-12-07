package svc

import (
	"net/http"
	"net/url"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"github.com/letya999/h-hub/shared/testkit"
)

var publishedCatalogFixture = ev1.CatalogSources{
	MCPRegistry: registryServers, ToolHive: toolhiveRawBranch, Smithery: smitheryCatalog,
	DockerArtifact: "docker.io/mcp/docker-mcp-catalog:latest",
}

func TestCatalogFetchUsesOnlyTheDeclaredOrigin(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.catalog-sources-as-data.declared-provider")
	sources := ev1.CatalogSources{MCPRegistry: "https://mirror.example/servers/"}
	canonical := registryVersionURL("io.example/clock", "1.2.3")
	target, err := configuredCatalogURL(sources, "mcp", canonical)
	if err != nil || target != "https://mirror.example/servers/io.example%2Fclock/versions/1.2.3" {
		t.Fatalf("installed route did not preserve the entry: %q, %v", target, err)
	}
	_, missing := configuredCatalogURL(sources, "smithery", smitheryCatalog+"fixture/clock")
	_, wrong := configuredCatalogURL(sources, "mcp", "https://undeclared.example/servers/clock")
	client := publicClient("mirror.example")
	redirect := client.CheckRedirect(&http.Request{URL: &url.URL{Scheme: "https", Host: "undeclared.example"}}, nil)
	testkit.Deny(t, "adr.catalog-sources-as-data.declared-provider", missing != nil && wrong != nil && redirect != nil)
}
