//go:build hhublive

package svc

import (
	"context"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
)

func TestLiveGitHubCatalogAndOCIResolveSamePin(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	set, profile := githubAccessFixture(t)
	set.Sources = publishedCatalogFixture
	var reviewed string
	inputs := append([]string{profile.Source, toolhiveRaw + "github/server.json",
		toolhiveWeb + "tree/main/registries/official/servers/github", profile.Image}, profile.Aliases...)
	for _, input := range inputs {
		source, err := set.readCatalog(ctx, ev1.CatalogReq{URL: input})
		if err != nil || source.Access == nil {
			t.Fatalf("intake %q: %v", input, err)
		}
		pin, err := resolveImage(ctx, ev1.ImageReq{Reference: source.Image})
		if err != nil {
			t.Fatal(err)
		}
		if pin.Reference != profile.Pin || reviewed != "" && reviewed != pin.Reference {
			t.Fatalf("GitHub launch pin changed from %q to %q", reviewed, pin.Reference)
		}
		reviewed = pin.Reference
	}
}

func TestLiveRegistryImageDiscovery(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	const ref = "ghcr.io/tjhop/prometheus-mcp-server:0.18.0"
	const entry = registryServers + "io.github.tjhop%2Fprometheus-mcp-server/versions/0.18.0"
	catalog := CatalogRecipes{Sources: publishedCatalogFixture}
	discovered, err := catalog.readCatalog(ctx, ev1.CatalogReq{URL: ref})
	if err != nil || discovered.Provenance != entry {
		t.Fatalf("OCI discovery returned %+v, %v", discovered, err)
	}
	explicit, err := catalog.readCatalog(ctx, ev1.CatalogReq{URL: ref, Source: entry})
	if err != nil || explicit.Image == "" || explicit.Image != discovered.Image {
		t.Fatalf("catalog and OCI disagree: %+v, %v", explicit, err)
	}
}
