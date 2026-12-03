//go:build hhublive

package svc

import (
	"context"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
)

func TestLiveToolHiveImageDiscoveryWithoutLabel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	const ref = "ghcr.io/stacklok/dockyard/uvx/mcp-server-time:2026.11.18"
	catalog := CatalogRecipes{Sources: publishedCatalogFixture}
	direct, err := catalog.readCatalog(ctx, ev1.CatalogReq{URL: ref})
	if err != nil {
		t.Fatal(err)
	}
	published, err := catalog.readCatalog(ctx, ev1.CatalogReq{URL: ref, Source: toolhiveRaw + "time/server.json"})
	if err != nil {
		t.Fatal(err)
	}
	if direct.Source != "toolhive" || direct.Name != published.Name ||
		direct.Version != published.Version || direct.Image == "" || direct.Image != published.Image {
		t.Fatalf("ToolHive discovery disagrees with the published server: %+v vs %+v", direct, published)
	}
}
