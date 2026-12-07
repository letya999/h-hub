package gates

import (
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
		name string
		doc  string
		want bool
	}{
		{"backtick resolves", "see `TestReal` here", true},
		{"link text resolves", "see [TestReal](x_test.go)", true},
		{"backtick stale", "see `TestGhost` here", false},
		{"link text stale", "see [TestGhost](x_test.go)", false},
		{"plural prose is not a ref", "[Tests](x_test.go) exist", true},
		{"plain mention is not a ref", "never TestGhost, they say", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeFixture(t, root, "real_test.go", "package x\nfunc TestReal(t) {}\n")
			writeFixture(t, root, "doc.md", c.doc)
			err := testLinks(root, map[string]bool{"TestReal": true})
			if got := err == nil; got != c.want {
				t.Errorf("pass=%v want %v (err %v)", got, c.want, err)
			}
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
	checkExpectedRefusal(t, DocsBudget(root), "")
	line := strings.Repeat("word ", docsMaxWords-6)
	writeFixture(t, root, "adr/2026-12-07-demo.md", line)
	checkExpectedRefusal(t, DocsBudget(root), "")
	writeFixture(t, root, "adr/2026-12-07-demo.md", line+"word")
	checkExpectedRefusal(t, DocsBudget(root), "words, max")
}
