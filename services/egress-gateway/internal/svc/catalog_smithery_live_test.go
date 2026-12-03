//go:build hhublive

package svc

import (
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
)

func TestLiveSmitheryCatalogResolvesDirectEndpoints(t *testing.T) {
	t.Parallel()
	for _, example := range []struct{ name, endpoint string }{
		{"upstash/context7-mcp", "https://mcp.context7.com/mcp"},
		{"vercel/grep", "https://mcp.grep.app/"},
	} {
		entry := smitheryCatalog + example.name
		record, err := (CatalogRecipes{Sources: publishedCatalogFixture}).readCatalog(t.Context(), ev1.CatalogReq{URL: entry})
		if err != nil || record.RemoteURL != example.endpoint || record.Provenance != entry {
			t.Fatalf("cannot resolve published direct endpoint for %s: %v", example.name, err)
		}
	}
}
