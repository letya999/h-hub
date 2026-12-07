package archtest

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const budgetSource = "tools/archtest/archtest.go"

var budgetRow = regexp.MustCompile(`^\s*"([^"]+)":\s+\{prod: [0-9]+, test: [0-9]+\},$`)

// Budget reports observed and allowed lines, or emits a patch that only lowers ceilings.
func Budget(root string, tighten bool) (string, error) {
	files, err := goFiles(root)
	if err != nil {
		return "", err
	}
	used, err := countLines(root, files, budgets)
	if err != nil {
		return "", err
	}
	if tighten {
		return tightenBudgets(root, budgets, used)
	}
	return budgetReport(used), nil
}

func budgetReport(used map[string]lineBudget) string {
	var report strings.Builder
	report.WriteString("path production/ceiling (delta) test/ceiling (delta)\n")
	serviceTotals := map[string]lineBudget{}
	for _, key := range slices.Sorted(maps.Keys(budgets)) {
		fact, cap := used[key], budgets[key]
		fmt.Fprintf(&report, "%s %d/%d (%+d) %d/%d (%+d)\n",
			key, fact.prod, cap.prod, fact.prod-cap.prod, fact.test, cap.test, fact.test-cap.test)
		if strings.HasPrefix(key, "services/") {
			service, _, _ := strings.Cut(strings.TrimPrefix(key, "services/"), "/")
			total := serviceTotals[service]
			serviceTotals[service] = lineBudget{prod: total.prod + fact.prod, test: total.test + fact.test}
		}
	}
	for _, service := range slices.Sorted(maps.Keys(serviceTotals)) {
		total := serviceTotals[service]
		fmt.Fprintf(&report, "service/%s %d prod %d test\n", service, total.prod, total.test)
	}
	return report.String()
}

func tightenBudgets(root string, table, used map[string]lineBudget) (string, error) {
	pending := map[string]lineBudget{}
	for _, key := range slices.Sorted(maps.Keys(table)) {
		if err := checkLineBudget(key, used[key], table[key]); err != nil {
			return "", err
		}
		if used[key] != table[key] {
			pending[key] = used[key]
		}
	}
	source, err := os.ReadFile(filepath.Join(root, budgetSource))
	if err != nil {
		return "", fmt.Errorf("read budget table: %w", err)
	}
	var hunks strings.Builder
	for i, line := range strings.Split(string(source), "\n") {
		line = strings.TrimSuffix(line, "\r")
		match := budgetRow.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		fact, ok := pending[match[1]]
		if !ok {
			continue
		}
		delete(pending, match[1])
		columns := strings.Index(line, "{")
		fmt.Fprintf(&hunks, "@@ -%d +%d @@\n-%s\n+%s{prod: %d, test: %d},\n",
			i+1, i+1, line, line[:columns], fact.prod, fact.test)
	}
	if len(pending) != 0 {
		return "", fmt.Errorf("cannot locate budget rows for %v", slices.Sorted(maps.Keys(pending)))
	}
	if hunks.Len() == 0 {
		return "", nil
	}
	return "--- a/" + budgetSource + "\n+++ b/" + budgetSource + "\n" + hunks.String(), nil
}
