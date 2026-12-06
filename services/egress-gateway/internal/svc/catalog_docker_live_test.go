//go:build hhublive

package svc

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
)

func TestLiveDockerCatalogPinsThePublishedImage(t *testing.T) {
	t.Parallel()
	const source = dockerCatalogRoot + "sequentialthinking/overview"
	record, err := (CatalogRecipes{Sources: publishedCatalogFixture}).readCatalog(t.Context(), ev1.CatalogReq{URL: source})
	_, version, _ := strings.Cut(record.Image, "@sha256:")
	want := ev1.CatalogRecord{Source: "docker", Name: "sequentialthinking", Version: version, Image: record.Image,
		Provenance: source, Tools: []string{"sequentialthinking"}, Repository: record.Repository}
	if err != nil || !reflect.DeepEqual(record, want) {
		t.Fatalf("resolve published Docker MCP entry: %+v, %v", record, errors.Unwrap(err))
	}
	pin, err := resolveImage(t.Context(), ev1.ImageReq{Reference: record.Image})
	if err != nil || !strings.HasPrefix(pin.Reference, "docker.io/mcp/sequentialthinking@sha256:") {
		t.Fatalf("resolve Docker Hub Linux manifest: %+v, %v", pin, errors.Unwrap(err))
	}
	direct, err := (CatalogRecipes{Sources: publishedCatalogFixture}).readCatalog(t.Context(), ev1.CatalogReq{URL: record.Image})
	if err != nil || direct.Image != pin.Reference || direct.Provenance != source {
		t.Fatalf("discover Docker catalog from the image address: %+v, %v", direct, errors.Unwrap(err))
	}
}

func TestLiveDockerPostmanIdentifiesItsDeclaredCredential(t *testing.T) {
	t.Parallel()
	const source = dockerCatalogRoot + "postman/config"
	record, err := (CatalogRecipes{Sources: publishedCatalogFixture}).readCatalog(t.Context(), ev1.CatalogReq{URL: source})
	if err != nil || !slices.ContainsFunc(record.Configuration, func(f ev1.CatalogFact) bool {
		return f.Name == "POSTMAN_API_KEY" && f.Role == "secret"
	}) {
		t.Fatalf("published Docker Postman credential was not identified: %v, %v", err, errors.Unwrap(err))
	}
}

func TestLiveDockerCatalogAtlassianUsesItsPublishedFacts(t *testing.T) {
	t.Parallel()
	catalog := CatalogRecipes{Sources: publishedCatalogFixture}
	record, err := catalog.readCatalog(t.Context(), ev1.CatalogReq{URL: dockerCatalogRoot + "atlassian/overview"})
	if err != nil {
		t.Fatal(httpapi.ErrorMessage(locale.EN, httpapi.Normalize(err)))
	}
	if len(record.Configuration) == 0 || record.Repository == nil || record.Repository.URL != "https://github.com/sooperset/mcp-atlassian" {
		t.Fatalf("Docker catalog lost configuration or source: %d fields, repository %+v", len(record.Configuration), record.Repository)
	}
	matches := catalog.searchDocker(t.Context(), "sooperset/mcp-atlassian")
	if len(matches) != 1 || matches[0].Repository == nil || *matches[0].Repository != *record.Repository {
		t.Fatalf("Docker catalog search lost the linked source: %+v", matches)
	}
}
