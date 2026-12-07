package archtest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRepo(t *testing.T) {
	t.Parallel()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if err := Check(root); err != nil {
		t.Error(err)
	}
}

// TestBudgetLines checks that ceilings allow deletion and refuse growth or unowned source.
func TestBudgetLines(t *testing.T) {
	t.Parallel()
	file := filepath.Join("..", "..", "testdata", "broken", "budget-lines", "one.go")
	for name, table := range map[string]map[string]lineBudget{
		"file-without-entry": nil,
		"over-budget":        {"one.go": {}},
	} {
		if err := budgetLines(filepath.Dir(file), []string{file}, table); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if err := budgetLines(filepath.Dir(file), []string{file}, map[string]lineBudget{"one.go": {prod: 100}}); err != nil {
		t.Fatalf("deletion left valid slack: %v", err)
	}
}

func TestBroken(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ fixture, omit, want string }{
		{"suppression-errcheck", "", "1 nolint:errcheck directives, max 0"},
		{"suppression-wrapcheck", "", "1 nolint:wrapcheck directives, max 0"},
		{"type-fields", "", "svc/Combined has 21 fields, max 20"},
		{"type-operations", "", "svc/Controller has 21 operations, max 20"},
		{"type-operations", "indirect.go", "svc/Controller has 21 operations, max 20"},
	} {
		t.Run(tc.fixture+"/"+tc.omit, func(t *testing.T) {
			t.Parallel()
			root := filepath.Join("..", "..", "testdata", "broken", tc.fixture)
			files, err := goFiles(root)
			if err != nil {
				t.Fatal(err)
			}
			files = slices.DeleteFunc(files, func(file string) bool { return filepath.Base(file) == tc.omit })
			if err := checkShapes(root, files, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}

func TestTighteningOnlyLowers(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	source := filepath.Join(root, budgetSource)
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	row := "\t\"tools/tracecheck\": {prod: 60, test: 0},\n"
	if err := os.WriteFile(source, []byte(strings.ReplaceAll(row, "\n", "\r\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	table := map[string]lineBudget{"tools/tracecheck": {prod: 60}}
	used := map[string]lineBudget{"tools/tracecheck": {prod: 59}}
	want := "--- a/" + budgetSource + "\n+++ b/" + budgetSource + "\n@@ -1 +1 @@\n-" + row +
		"+\t\"tools/tracecheck\": {prod: 59, test: 0},\n"
	patch, err := tightenBudgets(root, table, used)
	if err != nil || patch != want {
		t.Fatalf("expected decrease for the declared row, got %q, %v", patch, err)
	}
	used["tools/tracecheck"] = lineBudget{prod: 61}
	if patch, err := tightenBudgets(root, table, used); err == nil || patch != "" {
		t.Fatalf("increase must fail without a patch, got %q, %v", patch, err)
	}
}
