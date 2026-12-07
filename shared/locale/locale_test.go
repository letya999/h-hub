package locale

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestCatalogParity(t *testing.T) {
	t.Parallel()
	langs := Langs()
	if len(langs) < 2 {
		t.Fatal("need at least ru and en catalogs")
	}
	base := Catalog(langs[0])
	for _, l := range langs[1:] {
		cat := Catalog(l)
		for k := range base {
			if _, ok := cat[k]; !ok {
				t.Errorf("lang %s missing key %q", l, k)
			}
		}
		for k := range cat {
			if _, ok := base[k]; !ok {
				t.Errorf("lang %s has extra key %q", l, k)
			}
		}
	}
}

func TestTRendersByKey(t *testing.T) {
	t.Parallel()
	for _, l := range Langs() {
		got := T(l, "err.invalid-arg", "field", "state")
		if !strings.Contains(got, "state") {
			t.Errorf("lang %s: placeholder not replaced: %q", l, got)
		}
	}
}

func TestMissingKeyEchoes(t *testing.T) {
	t.Parallel()
	if got := T(EN, "err.no-such-key"); got != "err.no-such-key" {
		t.Fatalf("missing key must echo, got %q", got)
	}
	if _, ok := Lookup(EN, "err.no-such-key"); ok {
		t.Fatal("Lookup must report missing")
	}
}

func TestEveryKeyRenders(t *testing.T) {
	t.Parallel()
	for _, l := range Langs() {
		for k := range Catalog(l) {
			if T(l, k) == k {
				t.Errorf("lang %s key %q did not render", l, k)
			}
		}
	}
}

func TestCatalogKeysReferenced(t *testing.T) {
	t.Parallel()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	exact, prefixes := localeReferences(t, root)
	for key := range Catalog(EN) {
		if exact[key] || slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(key, p) }) {
			continue
		}
		t.Errorf("catalog key %q has no Go reference", key)
	}
}

func localeReferences(t *testing.T, root string) (map[string]bool, []string) { //nolint:gocognit,cyclop // the scan is one deliberate finite walk; splitting only hides its order
	t.Helper()
	exact := map[string]bool{}
	var prefixes []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(strings.TrimPrefix(strings.TrimPrefix(path, root), string(filepath.Separator)))
		switch {
		case d.IsDir() && (rel == ".git" || rel == "testdata"):
			return filepath.SkipDir
		case d.IsDir() || !strings.HasSuffix(path, ".go") || rel == "shared/locale/catalog.go":
			return nil
		}
		f, parseErr := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if parseErr != nil {
			return fmt.Errorf("parse locale references: %w", parseErr)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok {
				return true
			}
			text, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			exact[text] = true
			if len(text) >= 8 && (strings.HasSuffix(text, "-") || strings.HasSuffix(text, ".")) {
				prefixes = append(prefixes, text)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return exact, prefixes
}
