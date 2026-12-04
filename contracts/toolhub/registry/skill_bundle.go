package registry

import (
	"encoding/hex"
	"fmt"
	"io/fs"
	"strings"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func ReadSkillBundle(artifact fs.FS, source string) (map[string][]byte, string, error) {
	if source != "harness-bundled" && source != "harness-optional" {
		return nil, "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	raw, err := fs.ReadFile(artifact, "image.ref")
	if err != nil {
		return nil, "", fmt.Errorf("read runtime artifact pin: %w", err)
	}
	pin := strings.TrimSpace(string(raw))
	name, digest, _ := strings.Cut(pin, "@sha256:")
	decoded, err := hex.DecodeString(digest)
	if name == "" || err != nil || len(decoded) != 32 {
		return nil, "", fmt.Errorf("invalid runtime artifact pin")
	}
	file, err := artifact.Open(source + ".tar.gz")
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
