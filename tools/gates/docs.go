package gates

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	// Backticks and link text recognize Go's test naming convention.
	testRefRe = regexp.MustCompile("`Test[A-Z][A-Za-z0-9_]*`|\\[Test[A-Z][A-Za-z0-9_]*\\]")
	testDefRe = regexp.MustCompile(`func\s+(Test[A-Za-z0-9_]+)\s*\(`)
)

// Docs checks test references and service ownership links.
func Docs(root string) error {
	defs, err := testDefs(root)
	if err != nil {
		return err
	}
	return errors.Join(testLinks(root, defs), serviceReadmes(root))
}

func testDefs(root string) (map[string]bool, error) {
	defs := map[string]bool{}
	err := findInFiles(root, []string{"_test.go"}, func(_, line string, _ int) error {
		for _, m := range testDefRe.FindAllStringSubmatch(line, -1) {
			defs[m[1]] = true
		}
		return nil
	})
	return defs, err
}

// testLinks resolves Markdown test references against defined tests.
func testLinks(root string, defs map[string]bool) error {
	return findInFiles(root, []string{".md"}, func(rel, line string, n int) error {
		for _, m := range testRefRe.FindAllString(line, -1) {
			name := strings.Trim(m, "`[]")
			if !defs[name] {
				return fmt.Errorf("docs: %s:%d links to %s which does not exist", rel, n, name)
			}
		}
		return nil
	})
}

func serviceReadmes(root string) error {
	return walk(root, func(rel string, d fs.DirEntry) error {
		path := strings.Split(rel, "/")
		if d.IsDir() || len(path) != 3 || path[0] != "services" || path[2] != "README.md" {
			return nil
		}
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			return fmt.Errorf("docs: read %s: %w", rel, err)
		}
		if !strings.Contains(string(data), "](../../docs/ownership.md#"+path[1]+")") {
			return fmt.Errorf("docs: %s must link to its ownership section", rel)
		}
		return nil
	})
}
