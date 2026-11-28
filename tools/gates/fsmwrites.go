package gates

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var fsmUpdate = regexp.MustCompile(`(?i)\bUPDATE\s+(?:ONLY\s+)?"?fsm"?\s*\.\s*"?machines\b`)

// NoServiceFSMUpdates keeps machine updates, including deadlines, inside shared/fsm.
func NoServiceFSMUpdates(root string) error {
	return walk(root, func(rel string, d fs.DirEntry) error {
		if d.IsDir() || !strings.HasPrefix(rel, "services/") ||
			!hasExt(rel, ".go", ".sql") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			return fmt.Errorf("read %s: %w", rel, err)
		}
		if fsmUpdate.Match(data) {
			return fmt.Errorf("%s: update fsm machines through shared/fsm", rel)
		}
		return nil
	})
}
