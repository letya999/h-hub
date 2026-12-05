package gates

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// docsMaxLines is the measured documentation fact. The ratchet refuses
// growth and stale slack; lowering it belongs with the deletion.
const docsMaxLines = 1624

// DocsBudget limits product documentation and allows ADRs under adr/.
func DocsBudget(root string) error {
	if err := agentsLen(root); err != nil {
		return err
	}
	required := map[string]bool{
		"docs/ownership.md": false,
		"docs/passports.md": false, "docs/pitfalls.md": false, "docs/proof.md": false,
		"docs/threat-model.md": false, "docs/vision.md": false,
	}
	lines, err := countDocs(root, required)
	if err != nil {
		return err
	}
	for name, found := range required {
		if !found {
			return fmt.Errorf("docs-budget: missing %s", name)
		}
	}
	if lines > docsMaxLines {
		return fmt.Errorf("docs-budget: %d lines, max %d", lines, docsMaxLines)
	}
	if docsMaxLines*100 >= lines*103 {
		return fmt.Errorf("docs-budget: budget %d is at least 3%% above fact %d; lower the budget to %d", docsMaxLines, lines, lines)
	}
	return nil
}

func countDocs(root string, required map[string]bool) (int, error) {
	lines := 0
	err := walk(root, func(rel string, entry fs.DirEntry) error {
		if entry.IsDir() || rel == "adr/.gitkeep" {
			return nil
		}
		_, listed := required[rel]
		adr := strings.HasPrefix(rel, "adr/") && adrFileRe.MatchString(strings.TrimPrefix(rel, "adr/"))
		if !listed && !adr {
			if strings.HasPrefix(rel, "docs/") || strings.HasPrefix(rel, "adr/") {
				return fmt.Errorf("docs-budget: unexpected document %s", rel)
			}
			return nil
		}
		body, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			return fmt.Errorf("docs-budget: %w", err)
		}
		required[rel] = true
		lines += documentLines(body)
		return nil
	})
	return lines, err
}

func documentLines(body []byte) int {
	return strings.Count(strings.TrimSuffix(string(body), "\n"), "\n") + 1
}
