package gates

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLinkReferenceForms pins which markdown shapes count as test
// references: backtick and link-text forms resolve, prose plurals and
// negative examples in plain text do not.
func TestLinkReferenceForms(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, doc, want string
	}{
		{"backtick resolves", "see `TestReal` here", ""},
		{"link text resolves", "see [TestReal](x_test.go)", ""},
		{"backtick stale", "see `TestGhost` here", "links to TestGhost"},
		{"link text stale", "see [TestGhost](x_test.go)", "links to TestGhost"},
		{"plural prose is not a ref", "[Tests](x_test.go) exist", ""},
		{"plain mention is not a ref", "never TestGhost, they say", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeFixture(t, root, "doc.md", c.doc)
			checkExpectedRefusal(t, testLinks(root, map[string]bool{"TestReal": true}), c.want)
		})
	}
}

func writeFixture(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDocsBudgetCountsWords(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixture(t, root, "AGENTS.md", "# ok\n")
	for _, rel := range []string{"docs/ownership.md", "docs/passports.md", "docs/pitfalls.md", "docs/proof.md", "docs/threat-model.md", "docs/vision.md"} {
		writeFixture(t, root, rel, "x\n")
	}
	const demo = "adr/2026-12-07-demo.md"
	words := strings.Repeat("word\n", docsMaxWords-8)
	writeFixture(t, root, demo, words)
	checkExpectedRefusal(t, DocsBudget(root), "")
	writeFixture(t, root, demo, words+"word\n")
	checkExpectedRefusal(t, DocsBudget(root), "words, max")
	line := strings.Repeat("é", docsMaxLine)
	writeFixture(t, root, demo, line)
	checkExpectedRefusal(t, DocsBudget(root), "")
	writeFixture(t, root, demo, line+"é")
	checkExpectedRefusal(t, DocsBudget(root), "line over 208 characters")
	writeFixture(t, root, demo, "| "+line+" |")
	checkExpectedRefusal(t, DocsBudget(root), "line over 208 characters")
	writeFixture(t, root, demo, "| Title |\n| --- |\n| "+line+" |\n")
	checkExpectedRefusal(t, DocsBudget(root), "")
	const catalog = "adr/2026-11-30-connector-catalog.md"
	const sections = "## Context\n\n## Decision\n\n## Owner decisions\n\n## Invariants\n\n"
	writeFixture(t, root, catalog, sections+"~~~md\n## Rejected\n~~~\n")
	checkExpectedRefusal(t, DocsBudget(root), "needs section Rejected")
	writeFixture(t, root, catalog, sections+"## Rejected\n")
	for i := range adrMaxFiles - 2 {
		writeFixture(t, root, fmt.Sprintf("adr/2026-12-07-extra-%d.md", i), "# ADR\n")
	}
	checkExpectedRefusal(t, DocsBudget(root), "")
	writeFixture(t, root, "adr/2026-12-07-over-ceiling.md", "# ADR\n")
	checkExpectedRefusal(t, DocsBudget(root), "more than 56 ADRs")
}
