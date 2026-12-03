//go:build hhublive

package svc

import (
	_ "embed"
	"errors"
	"reflect"
	"strings"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

//go:embed testdata/postman-access.yaml
var postmanAccessFixture []byte

func TestLiveDockerCatalogPinsThePublishedImage(t *testing.T) {
	t.Parallel()
	const source = dockerCatalogRoot + "sequentialthinking/overview"
	record, err := (CatalogRecipes{Sources: publishedCatalogFixture}).readCatalog(t.Context(), ev1.CatalogReq{URL: source})
	_, version, _ := strings.Cut(record.Image, "@sha256:")
	want := ev1.CatalogRecord{Source: "docker", Name: "sequentialthinking", Version: version, Image: record.Image,
		Provenance: source, Tools: []string{"sequentialthinking"}}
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

func TestLiveReviewedDockerPostmanUsesItsPinnedAccessRecipe(t *testing.T) {
	t.Parallel()
	catalog, err := LoadCatalogRecipes(postmanAccessFixture)
	if err != nil {
		t.Fatal(err)
	}
	const source = dockerCatalogRoot + "postman/overview"
	catalog.Sources = publishedCatalogFixture
	record, err := catalog.readCatalog(t.Context(), ev1.CatalogReq{URL: source})
	profile := catalog.references["docker.io/mcp/postman:latest"]
	if err != nil || !reflect.DeepEqual(record, profile.record(profile.Pin, source)) {
		t.Fatalf("published Postman Linux image did not get its reviewed access recipe: %v", err)
	}
}

func TestLiveDockerPostmanIdentifiesItsDeclaredCredential(t *testing.T) {
	t.Parallel()
	const source = dockerCatalogRoot + "postman/config"
	_, err := (CatalogRecipes{Sources: publishedCatalogFixture}).readCatalog(t.Context(), ev1.CatalogReq{URL: source})
	want := herrors.New(herrors.CodeInvalid, "err.docker-catalog-credentials")
	want.Args = map[string]any{"fields": "POSTMAN_API_KEY"}
	if !reflect.DeepEqual(err, want) {
		t.Fatalf("published Docker Postman credential was not identified: %v, %v", err, errors.Unwrap(err))
	}
}
