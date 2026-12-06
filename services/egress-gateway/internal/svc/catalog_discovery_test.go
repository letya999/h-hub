package svc

import (
	"context"
	"fmt"
	"strings"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

const discoveryRepo = "ghcr.io/example/clock-image"
const discoveryServer = "io.example/clock"

func TestGitHubPackageOCIUsesThePublishedRepository(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ link, image string }{
		{"https://github.com/example/clock/pkgs/container/clock", "ghcr.io/example/clock"},
		{"https://github.com/example/clock/pkgs/container/collection%2Fclock?tag=v1", "ghcr.io/example/collection/clock:v1"},
		{"https://github.com/example/clock/pkgs/container/collection%2F..%2Fclock", ""},
		{"https://github.com.example.org/example/clock/pkgs/container/clock", ""},
	} {
		if got := githubPackageOCI(tc.link); got != tc.image {
			t.Errorf("GitHub package %s resolved to %q, want %q", tc.link, got, tc.image)
		}
	}
	ref, err := imageReference("ghcr.io/example/clock")
	if err != nil || ref.selector != "latest" {
		t.Fatalf("untagged GHCR selector = %q, %v", ref.selector, err)
	}
}

func TestGitImageRequiresMatchingSourceAndRevision(t *testing.T) {
	t.Parallel()
	candidate := ev1.CatalogRecord{Name: "example/clock", Version: strings.Repeat("a", 40)}
	image := inspectedImage{source: "https://github.com/example/clock", revision: candidate.Version}
	if !matchesGitRevision(image, candidate) {
		t.Fatal("the image from the exact repository and commit was refused")
	}
	image.revision = strings.Repeat("b", 40)
	if matchesGitRevision(image, candidate) {
		t.Fatal("the image from a different commit was accepted")
	}
}

func TestDiscoverPublishedOCISelectsTheRequestedVersion(t *testing.T) {
	t.Parallel()
	image := discoveryImage(":old-build")
	first := registryVersionPage{Servers: []registryVersion{
		publishedFixture("3", "active", discoveryRepo+":new-build"),
		publishedFixture("2", "active", "ghcr.io/example/different:old-build"),
		publishedFixture("2", "deprecated", discoveryRepo+":old-build"),
	}}
	first.Metadata.NextCursor = "next"
	versions := func(_ context.Context, name, cursor string) (registryVersionPage, error) {
		if name != discoveryServer {
			return registryVersionPage{}, fmt.Errorf("unexpected publisher %q", name)
		}
		switch cursor {
		case "":
			return first, nil
		case "next":
			return registryVersionPage{Servers: []registryVersion{publishedFixture("1", "active", discoveryRepo+":old-build")}}, nil
		default:
			return registryVersionPage{}, fmt.Errorf("unexpected cursor %q", cursor)
		}
	}
	record, err := (CatalogRecipes{}).discoverPublishedOCI(t.Context(), image, versions, unexpectedDiscoveryResolve)
	wantURL := registryServers + "io.example%2Fclock/versions/1"
	if err != nil || record.Version != "1" || record.Image != image.Reference || record.Provenance != wantURL {
		t.Fatalf("discovery returned %+v, %v", record, err)
	}
}

func TestDiscoverPublishedOCIRequiresThePublishedPin(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-recipe-source.reviewed-pin")
	image := discoveryImage(":alias")
	versions := func(context.Context, string, string) (registryVersionPage, error) {
		return registryVersionPage{Servers: []registryVersion{publishedFixture("1", "active", discoveryRepo+":published")}}, nil
	}
	for _, tc := range []struct {
		name, pin string
		want      herrors.Code
	}{
		{"matches", image.Reference, ""},
		{"different", discoveryRepo + "@sha256:" + strings.Repeat("b", 64), herrors.CodeInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			resolve := func(_ context.Context, req ev1.ImageReq) (ev1.Image, error) {
				if req.Reference != discoveryRepo+":published" {
					return unexpectedDiscoveryResolve(t.Context(), req)
				}
				return ev1.Image{Reference: tc.pin}, nil
			}
			record, err := (CatalogRecipes{}).discoverPublishedOCI(t.Context(), image, versions, resolve)
			if tc.want != "" {
				testkit.Deny(t, "adr.connector-recipe-source.reviewed-pin", herrors.CodeOf(err) == tc.want && record.Image == "")
				return
			}
			if err != nil || record.Image != image.Reference {
				t.Fatalf("pin discovery returned %+v, %v", record, err)
			}
		})
	}
}

func discoveryImage(selector string) inspectedImage {
	return inspectedImage{Image: ev1.Image{Reference: discoveryRepo + "@sha256:" + strings.Repeat("a", 64)},
		requested: registryImage{host: "ghcr.io", name: "example/clock-image", selector: strings.TrimPrefix(selector, ":")}, catalog: discoveryServer}
}

func publishedFixture(version, status, ref string) registryVersion {
	pkg := catalogPackage{RegistryType: "oci", Identifier: ref}
	pkg.Transport.Type = "stdio"
	out := registryVersion{Server: catalogServer{Name: discoveryServer, Version: version, Packages: []catalogPackage{pkg}}}
	out.Meta.Official.Status = status
	return out
}

func unexpectedDiscoveryResolve(_ context.Context, req ev1.ImageReq) (ev1.Image, error) {
	return ev1.Image{}, fmt.Errorf("unexpected image lookup %q", req.Reference)
}
