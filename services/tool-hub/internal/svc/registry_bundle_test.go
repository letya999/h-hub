package svc

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	regwire "github.com/letya999/h-hub/contracts/toolhub/registry"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBundledSkillRequiresCompletePinnedArchive(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	pin := "docker.io/example/runtime:1.0@sha256:" + strings.Repeat("a", 64)
	if err := os.WriteFile(filepath.Join(dir, "image.ref"), []byte(pin+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	contents := []byte("---\nname: example\n---\n")
	raw := bundledSkillBytes(t, contents)
	bundle := filepath.Join(dir, "harness-bundled.tar.gz")
	if err := os.WriteFile(bundle, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	archive, image, err := regwire.ReadSkillBundle(os.DirFS(dir), "harness-bundled")
	if err != nil || image != pin || !bytes.Equal(archive["example/SKILL.md"], contents) {
		t.Fatalf("pinned archive: %q %+v %v", image, archive, err)
	}
	if err := os.WriteFile(bundle, raw[:len(raw)-1], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := regwire.ReadSkillBundle(os.DirFS(dir), "harness-bundled"); err == nil {
		t.Fatal("incomplete bundle was published")
	}
}

func bundledSkillBytes(t *testing.T, contents []byte) []byte {
	t.Helper()
	var encoded bytes.Buffer
	stream := gzip.NewWriter(&encoded)
	writer := tar.NewWriter(stream)
	if err := writer.WriteHeader(&tar.Header{Name: "./example/SKILL.md", Mode: 0o644, Size: int64(len(contents))}); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(contents); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}
