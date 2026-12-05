package archtest

import (
	"path/filepath"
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

// TestBudgetLines proves the three line-budget rules: a file without an
// entry, growth past the ceiling and slack of three percent or more.
func TestBudgetLines(t *testing.T) {
	t.Parallel()
	file := filepath.Join("testdata", "broken", "budget-lines", "one.go")
	for name, table := range map[string]map[string]lineBudget{
		"file-without-entry": nil,
		"over-budget":        {"one.go": {}},
		"stale-slack":        {"one.go": {prod: 100}},
	} {
		if err := budgetLines(filepath.Dir(file), []string{file}, table); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
