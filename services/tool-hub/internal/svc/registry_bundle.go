package svc

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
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
	file, err := os.Open(filepath.Join(dir, source+".tar.gz"))
	if err != nil {
		return nil, "", fmt.Errorf("open skill bundle: %w", err)
	}
	defer file.Close() //nolint:errcheck // read-only artifact
	tree, err := thv1.DecodeSkillBundle(file)
	if err != nil {
		return nil, "", fmt.Errorf("decode skill bundle: %w", err)
	}
	return tree, pin, nil
}
