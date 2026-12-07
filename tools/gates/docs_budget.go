package gates

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// docsMaxWords is the measured word ceiling before ADR consolidation.
const docsMaxWords = 23626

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
	words, err := countDocs(root, required)
	if err != nil {
		return err
	}
	for name, found := range required {
		if !found {
			return fmt.Errorf("docs-budget: missing %s", name)
		}
	}
	if words > docsMaxWords {
		return fmt.Errorf("docs-budget: %d words, max %d", words, docsMaxWords)
	}
	return nil
}

func countDocs(root string, required map[string]bool) (int, error) {
	words := 0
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
		words += len(strings.Fields(string(body)))
		return nil
	})
	return words, err
}

func documentLines(body []byte) int {
	return strings.Count(strings.TrimSuffix(string(body), "\n"), "\n") + 1
}
