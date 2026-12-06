//go:build hhublive

package svc

import (
	"context"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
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

func TestLiveGHCRImageUsesARevisionFromItsSourceRepository(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	catalog := CatalogRecipes{Sources: publishedCatalogFixture}
	for _, source := range []string{"https://github.com/sooperset/mcp-atlassian/pkgs/container/mcp-atlassian", "ghcr.io/sooperset/mcp-atlassian"} {
		record, err := catalog.readCatalog(ctx, ev1.CatalogReq{URL: source})
		if err != nil {
			t.Fatal(err)
		}
		if record.Image == "" || record.Repository == nil || record.Repository.Commit == "" || len(record.Configuration) == 0 {
			t.Fatalf("GHCR catalog record is incomplete for %s", record.Image)
		}
	}
}

func TestLiveDockerHubImageFindsItsCatalogConfiguration(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	catalog := CatalogRecipes{Sources: publishedCatalogFixture}
	for _, source := range []string{"https://hub.docker.com/r/zereight050/gitlab-mcp", "docker.io/zereight050/gitlab-mcp:latest"} {
		record, err := catalog.readCatalog(ctx, ev1.CatalogReq{URL: source})
		if err != nil {
			t.Fatalf("Docker Hub configuration was not resolved: %s", httpapi.ErrorMessage(locale.EN, httpapi.Normalize(err)))
		}
		if record.Name != "io.github.zereight/gitlab-mcp" || len(record.Configuration) == 0 {
			t.Fatalf("unexpected Docker Hub catalog record %s", record.Name)
		}
	}
}

func TestLiveGitHubRepositoryPrefersTheVerifiedPublishedImage(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	catalog := CatalogRecipes{Sources: publishedCatalogFixture}
	record, err := catalog.readCatalog(ctx, ev1.CatalogReq{URL: "https://github.com/sooperset/mcp-atlassian"})
	if err != nil {
		t.Fatalf("published image discovery: %s", httpapi.ErrorMessage(locale.EN, httpapi.Normalize(err)))
	}
	if record.Git != nil || record.Repository == nil || record.Repository.Commit == "" || record.Image == "" || len(record.Configuration) == 0 {
		t.Fatalf("repository did not resolve to its pinned published image: %s", record.Image)
	}
}
