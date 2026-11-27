package gates

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestHeadingsOf pins the README template comparison: the document H1
// is a per-service title, not a template section; level-2+ headings
// are compared verbatim and in order.
func TestHeadingsOf(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		doc  string
		want []string
	}{
		{"h1 skipped", "# svc\n\n## Purpose\n## Owns\n", []string{"## Purpose", "## Owns"}},
		{"no h1", "## Purpose\n## Owns\n", []string{"## Purpose", "## Owns"}},
		{"levels kept", "# t\n## A\n### sub\n## B\n", []string{"## A", "### sub", "## B"}},
		{"empty", "no headings\n", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := headingsOf(c.doc); !slices.Equal(got, c.want) {
				t.Errorf("headingsOf = %v, want %v", got, c.want)
			}
		})
	}
}

// TestLinkReferenceForms pins which markdown shapes count as test
// references: backtick and link-text forms resolve, prose plurals and
// negative examples in plain text do not, and docs/phases records are
// exempt as dated history.
func TestLinkReferenceForms(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		doc  string
		path string
		want bool
	}{
		{"backtick resolves", "see `TestReal` here", "doc.md", true},
		{"link text resolves", "see [TestReal](x_test.go)", "doc.md", true},
		{"backtick stale", "see `TestGhost` here", "doc.md", false},
		{"link text stale", "see [TestGhost](x_test.go)", "doc.md", false},
		{"plural prose is not a ref", "[Tests](x_test.go) exist", "doc.md", true},
		{"plain mention is not a ref", "never TestGhost, they say", "doc.md", true},
		{"phases exempt", "see [TestGhost](x_test.go)", "docs/phases/01-report.md", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeFixture(t, root, "real_test.go", "package x\nfunc TestReal(t) {}\n")
			writeFixture(t, root, c.path, c.doc)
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
