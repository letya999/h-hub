package svc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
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

func TestVerifiedImageSourceReadsOnlyTheCommitNamedInItsLabels(t *testing.T) {
	t.Parallel()
	revision := strings.Repeat("c", 40)
	image := discoveryImage(":latest")
	image.source, image.revision = "https://github.com/example/clock", revision
	raw := "https://raw.githubusercontent.com/example/clock/" + revision + "/"
	fixture := map[string][]byte{
		"https://api.github.com/repos/example/clock/commits/" + revision: []byte(fmt.Sprintf(`{"sha":%q,"url":%q}`, revision, "https://api.github.com/repos/example/clock/commits/"+revision)),
		raw + "smithery.yaml": []byte("startCommand:\n  configSchema:\n    properties:\n      clockToken:\n        format: password\n"),
		raw + ".env.example":  []byte("CLOCK_TOKEN=placeholder\n"),
	}
	fetch := func(_ context.Context, address string) ([]byte, error) {
		if data := fixture[address]; data != nil {
			return data, nil
		}
		if strings.HasPrefix(address, raw) {
			return nil, herrors.New(herrors.CodeNotFound, "err.not-found")
		}
		t.Errorf("unexpected declaration URL: %s", address)
		return nil, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	record, err := (CatalogRecipes{}).verifiedImageSource(t.Context(), image, fetch)
	if err != nil || record.Image != image.Reference || !reflect.DeepEqual(record.Repository, &ev1.CatalogRevision{URL: image.source, Commit: revision}) {
		t.Fatalf("verified image recipe: %+v, %v", record, err)
	}
	if !reflect.DeepEqual(record.Configuration, []ev1.CatalogFact{{Name: "CLOCK_TOKEN", Role: "secret",
		Property: "environmentVariables", Source: raw + ".env.example", Format: "password", Proposed: true}}) {
		t.Fatalf("field provenance: %+v", record.Configuration)
	}
	image.revision = ""
	if _, err := (CatalogRecipes{}).verifiedImageSource(t.Context(), image, fetch); herrors.CodeOf(err) != herrors.CodeNotFound {
		t.Fatalf("image without a revision was accepted: %v", err)
	}
}

func TestGitReferenceSelectsPublishedImageBeforeReadingAnArchive(t *testing.T) {
	t.Parallel()
	revision := strings.Repeat("b", 40)
	img := discoveryImage(":latest")
	img.source, img.revision = "https://github.com/example/clock", revision
	raw := "https://raw.githubusercontent.com/example/clock/"
	artifacts := map[string]string{
		raw + "HEAD/server.json": fmt.Sprintf(`{"packages":[{"registryType":"oci","identifier":%q,"transport":{"type":"stdio"}}]}`, discoveryRepo),
		"https://api.github.com/repos/example/clock/commits/" + revision: fmt.Sprintf(`{"sha":%q,"url":%q}`, revision, "https://api.github.com/repos/example/clock/commits/"+revision),
		raw + revision + "/.env.example":                                 "CLOCK_TOKEN=placeholder",
	}
	source := gitPublication{repo: "example/clock", fetch: gitArtifactFixture(t, raw+revision+"/", artifacts),
		resolve: func(_ context.Context, ref string) (inspectedImage, error) {
			if ref != discoveryRepo {
				t.Errorf("unexpected image candidate: %s", ref)
			}
			return img, nil
		}}
	record, err := (CatalogRecipes{}).readGitReference(t.Context(), source)
	if err != nil || record.Git != nil || !reflect.DeepEqual(record.Repository, &ev1.CatalogRevision{URL: img.source, Commit: revision}) || record.Image != img.Reference {
		t.Fatalf("repository resolved incorrectly: %+v, %v", record, err)
	}
}

func gitArtifactFixture(t *testing.T, prefix string, artifacts map[string]string) func(context.Context, string) ([]byte, error) {
	t.Helper()
	return func(_ context.Context, address string) ([]byte, error) {
		if value, ok := artifacts[address]; ok {
			return []byte(value), nil
		}
		if !strings.HasPrefix(address, prefix) {
			t.Errorf("unexpected Git request: %s", address)
		}
		return nil, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
}

func TestDockerRepositoryLinkNormalizesToItsImage(t *testing.T) {
	t.Parallel()
	ref := dockerHubImage("https://hub.docker.com/r/example/clock-image")
	image, err := imageReference(ref)
	if err != nil || [2]string{ref, image.selector} != [2]string{"docker.io/example/clock-image", "latest"} {
		t.Fatalf("Docker reference: %+v, %v", image, err)
	}
}

func TestGitHubRateLimitDoesNotTurnEvery403IntoThrottling(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		status          int
		remaining, want string
	}{
		{http.StatusForbidden, "0", "err.github-rate-limit"},
		{http.StatusForbidden, "100", ""},
		{http.StatusTooManyRequests, "", "err.github-rate-limit"},
	} {
		t.Run(fmt.Sprint(tc.status, "-", tc.remaining), func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodGet, "https://api.github.com/repos/example/clock/commits/HEAD", nil)
			_, err := readDownload(&http.Response{Request: req, StatusCode: tc.status, Body: io.NopCloser(strings.NewReader("")),
				Header: http.Header{"X-Ratelimit-Remaining": {tc.remaining}, "X-Ratelimit-Reset": {"1800000000"}}}, 128)
			var got *herrors.Error
			if tc.want == "" {
				if !errors.Is(err, upstreamStatus(http.StatusForbidden)) {
					t.Fatalf("GitHub refusal changed: %v", err)
				}
				return
			}
			if !errors.As(err, &got) || got.Key != tc.want || !reflect.DeepEqual(got.Details, map[string]any{"reset": "2027-01-15T08:00:00Z"}) {
				t.Fatalf("GitHub throttling lost its typed outcome: %v", err)
			}
		})
	}
}

func TestGitImageRequiresMatchingSourceAndRevision(t *testing.T) {
	t.Parallel()
	candidate := gitPublication{repo: "example/clock", revision: strings.Repeat("a", 40)}
	image := inspectedImage{source: "https://github.com/example/clock", revision: candidate.revision}
	if !candidate.matchesImage(image) {
		t.Fatal("the image from the exact repository and commit was refused")
	}
	image.revision = strings.Repeat("b", 40)
	if candidate.matchesImage(image) {
		t.Fatal("the image from a different commit was accepted")
	}
	candidate.revision = ""
	if !candidate.matchesImage(image) {
		t.Fatal("a repository link without an explicit commit refused the published image revision")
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
	record, err := discoverPublishedOCI(t.Context(), image, versions, unexpectedDiscoveryResolve)
	wantURL := registryServers + "io.example%2Fclock/versions/1"
	if err != nil || [3]string{record.Version, record.Image, record.Provenance} != [3]string{"1", image.Reference, wantURL} {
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
			record, err := discoverPublishedOCI(t.Context(), image, versions, resolve)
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
