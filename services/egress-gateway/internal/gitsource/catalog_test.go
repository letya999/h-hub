package gitsource

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestGitCatalogPinsTheArchiveBeforeUsingADeclaration(t *testing.T) {
	t.Parallel()
	commit := strings.Repeat("a", 40)
	source := "https://codeload.github.com/acme/fixture/tar.gz/" + commit
	archive := gitCatalogFixture(t, "fixture-"+commit+"/server.py")
	fetch := func(_ context.Context, url string) ([]byte, error) {
		switch url {
		case "https://api.github.com/repos/acme/fixture/commits/HEAD":
			return []byte(fmt.Sprintf(`{"sha":%q}`, commit)), nil
		case source:
			return archive, nil
		default:
			return nil, fmt.Errorf("unexpected source %q", url)
		}
	}
	declaration := ev1.DeclaredAccess{Source: source, Pin: fmt.Sprintf("%x", sha256.Sum256(archive))}
	got, err := Read(t.Context(), "acme/fixture", "", []ev1.DeclaredAccess{declaration}, fetch)
	if err != nil || got.Git == nil || got.Git.Validate() != nil || got.Git.Git.Commit != commit ||
		!slices.Equal(got.LaunchArgs, []string{"/usr/local/bin/python3", "-I", wv1.GitSourceDir + "/server.py"}) {
		t.Fatalf("Git discovery failed to pin the reviewed entry: %+v %v", got, err)
	}
	if _, err := Read(t.Context(), "acme/fixture", commit, nil, fetch); herrors.CodeOf(err) != herrors.CodeNotFound {
		t.Fatalf("Git accepted an undeclared authentication mode: %v", err)
	}
	archive = gitCatalogFixture(t, "fixture-"+commit+"/mcp_server.py")
	if _, err := Read(t.Context(), "acme/fixture", commit, []ev1.DeclaredAccess{declaration}, fetch); herrors.CodeOf(err) != herrors.CodeConflict {
		t.Fatalf("Git accepted a declaration for different bytes: %v", err)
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
