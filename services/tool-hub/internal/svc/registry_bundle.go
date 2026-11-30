package svc

import (
	"compress/gzip"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func readSkillBundle(dir, source string) (skillTree, string, error) {
	if source != "harness-bundled" && source != "harness-optional" {
		return nil, "", fileRefusal("err.invalid-arg")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "image.ref"))
	if err != nil {
		return nil, "", fmt.Errorf("read runtime artifact pin: %w", err)
	}
	pin := strings.TrimSpace(string(raw))
	name, digest, _ := strings.Cut(pin, "@sha256:")
	decoded, err := hex.DecodeString(digest)
	if name == "" || err != nil || len(decoded) != 32 {
		return nil, "", fmt.Errorf("invalid runtime artifact pin")
	}
	tree, err := openSkillBundle(filepath.Join(dir, source+".tar.gz"))
	return tree, pin, err
}

func openSkillBundle(path string) (skillTree, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open skill bundle: %w", err)
	}
	defer f.Close() //nolint:errcheck // read-only artifact
	stream, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("open compressed skill bundle: %w", err)
	}
	defer stream.Close() //nolint:errcheck // validated by reading through EOF
	bounded := &io.LimitedReader{R: stream, N: 64<<20 + 1}
	tree, err := readHarnessSkillArchive(bounded, ".")
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(io.Discard, bounded); err != nil {
		return nil, fmt.Errorf("verify compressed skill bundle: %w", err)
	}
	if bounded.N == 0 {
		return nil, fileRefusal("err.skill-limit")
	}
	return tree, nil
}
