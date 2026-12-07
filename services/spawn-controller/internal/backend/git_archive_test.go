package backend

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"strings"
	"testing"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestGitArchiveCannotChooseTheBuilderDockerfile(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.package-hosts.reviewed-build")
	const attacker = "ADD https://example.invalid/content /tmp/unreviewed"
	body := gitFixtureArchive(t, &tar.Header{Name: "checkout/Dockerfile", Typeflag: tar.TypeReg}, attacker)
	ctx, err := gitBuildContext("sha256:base", wv1.GitArchiveLock{BuildArgv: []string{"/bin/true"}}, body)
	if err != nil {
		t.Fatal(err)
	}
	reader := tar.NewReader(ctx)
	file, err := reader.Next()
	if err != nil || file.Name != "Dockerfile" {
		t.Fatalf("missing platform Dockerfile: %v", err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Deny(t, "adr.package-hosts.reviewed-build", !strings.Contains(string(data), attacker) && strings.Contains(string(data), `RUN ["/bin/true"]`))
	source, err := reader.Next()
	if err != nil || source.Name != "source/Dockerfile" {
		t.Fatalf("archive file escaped its source directory: %v", err)
	}
}

func TestGitArchiveRefusesTraversalAndNonregularFiles(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.package-hosts.reviewed-build")
	for _, header := range []*tar.Header{
		{Name: "checkout/../outside", Typeflag: tar.TypeReg},
		{Name: "checkout/link", Typeflag: tar.TypeSymlink, Linkname: "/etc/hhub"},
		{Name: "checkout/file\\outside", Typeflag: tar.TypeReg},
	} {
		_, err := gitBuildContext("sha256:base", wv1.GitArchiveLock{}, gitFixtureArchive(t, header, ""))
		testkit.Deny(t, "adr.package-hosts.reviewed-build", err != nil)
	}
}

func gitFixtureArchive(t *testing.T, h *tar.Header, body string) []byte {
	t.Helper()
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	w := tar.NewWriter(gz)
	h.Mode, h.Size = 0o644, int64(len(body))
	if err := w.WriteHeader(h); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
