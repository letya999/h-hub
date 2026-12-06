package gitsource

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestGitCatalogDerivesThePinnedLaunchWithoutADeclaration(t *testing.T) {
	t.Parallel()
	commit := strings.Repeat("a", 40)
	source := "https://codeload.github.com/acme/fixture/tar.gz/" + commit
	archive := gitCatalogFixture(t, "fixture-"+commit+"/server.py")
	fetch := func(_ context.Context, url string) ([]byte, error) {
		switch url {
		case "https://api.github.com/repos/acme/old-fixture/commits/HEAD", "https://api.github.com/repos/acme/old-fixture/commits/" + commit:
			return []byte(fmt.Sprintf(`{"sha":%q,"url":%q}`, commit, "https://api.github.com/repos/acme/fixture/commits/"+commit)), nil
		case source:
			return archive, nil
		default:
			return nil, fmt.Errorf("unexpected source %q", url)
		}
	}
	for _, revision := range []string{"", commit} {
		got, err := Read(t.Context(), "acme/old-fixture", revision, fetch)
		if err != nil || got.Git == nil || got.Git.Validate() != nil || got.Provenance != source ||
			!slices.Equal(got.LaunchArgs, []string{"/usr/local/bin/python3", "-I", wv1.GitSourceDir + "/server.py"}) {
			t.Fatalf("Git discovery failed to derive the pinned entry: %+v %v", got, err)
		}
		if !got.SourceRenamed || got.Access != nil {
			t.Fatalf("Git discovery lost provenance or invented access facts: %+v", got)
		}
	}
}

func TestGitCatalogNamesALaunchGap(t *testing.T) {
	t.Parallel()
	commit := strings.Repeat("b", 40)
	source := "https://codeload.github.com/acme/fixture/tar.gz/" + commit
	archive := gitCatalogFixture(t, "fixture-"+commit+"/README.md")
	fetch := func(_ context.Context, url string) ([]byte, error) {
		if url == "https://api.github.com/repos/acme/fixture/commits/"+commit {
			return []byte(fmt.Sprintf(`{"sha":%q,"url":%q}`, commit, url)), nil
		}
		if url != source {
			return nil, fmt.Errorf("unexpected source %q", url)
		}
		return archive, nil
	}
	_, err := Read(t.Context(), "acme/fixture", commit, fetch)
	var refusal *herrors.Error
	if !errors.As(err, &refusal) || refusal.Key != "err.connector-needs-review" || refusal.Args["part"] != "launch" {
		t.Fatalf("Git launch gap was not typed: %v", err)
	}
}

func gitCatalogFixture(t *testing.T, name string) []byte {
	t.Helper()
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	a := tar.NewWriter(z)
	const body = "secret-marker-for-the-source-fact-proof"
	if err := a.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
