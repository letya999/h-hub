package gates

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type invariantRow struct {
	status string
	owner  string
	file   string
	test   string
	deny   string
}

var scenarioRe = regexp.MustCompile(`\]\(\.\./([^)#]+_test\.go)#(Test[A-Za-z0-9_]+)\)`)

func invariantRows(root string, verifyEvidence bool) (map[string]invariantRow, error) {
	data, err := os.ReadFile(filepath.Join(root, "docs", "proof.md"))
	if err != nil {
		return nil, fmt.Errorf("trace: read register: %w", err)
	}
	rows := map[string]invariantRow{}
	for n, line := range strings.Split(string(data), "\n") {
		if verifyEvidence && passingProofLabel.MatchString(line) {
			if err := checkPassingProof(root, line); err != nil {
				return nil, fmt.Errorf("trace: proof line %d: %w", n+1, err)
			}
		}
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		id, row, err := parseInvariantRow(line)
		if err != nil {
			return nil, fmt.Errorf("trace: register line %d: %w", n+1, err)
		}
		if _, exists := rows[id]; exists {
			return nil, fmt.Errorf("trace: duplicate register ID %s", id)
		}
		rows[id] = row
	}
	return rows, nil
}

func parseInvariantRow(line string) (string, invariantRow, error) {
	cells := strings.Split(line, "|")
	if len(cells) != 7 {
		return "", invariantRow{}, fmt.Errorf("expected five columns")
	}
	id := strings.Trim(strings.TrimSpace(cells[1]), "`")
	row := invariantRow{status: strings.TrimSpace(cells[2]), owner: strings.TrimSpace(cells[3]),
		deny: strings.TrimSpace(cells[5])}
	if m := scenarioRe.FindStringSubmatch(cells[4]); m != nil {
		row.file, row.test = m[1], m[2]
	}
	if row.owner == "" || row.deny == "" || (row.status != "proved" && row.status != "deferred") {
		return "", invariantRow{}, fmt.Errorf("incomplete row %s", id)
	}
	if row.status == "proved" && row.test == "" {
		return "", invariantRow{}, fmt.Errorf("proved %s has no scenario", id)
	}
	return id, row, nil
}

func checkRegister(root string, rows map[string]invariantRow,
	declared map[string]bool) error {
	for id := range declared {
		if _, ok := rows[id]; !ok {
			return fmt.Errorf("trace: unregistered %s", id)
		}
	}
	for id, row := range rows {
		if !declared[id] {
			return fmt.Errorf("trace: undeclared %s", id)
		}
		if row.test != "" {
			if err := checkScenario(root, id, row); err != nil {
				return err
			}
		}
	}
	return nil
}

func declaredIDs(adrs map[string]string, caps map[string]bool) map[string]bool {
	ids := make(map[string]bool, len(adrs)+len(caps)+len(sysIDs))
	for id := range sysIDs {
		ids["sys."+id] = true
	}
	for id := range caps {
		ids["cap."+id] = true
	}
	for id := range adrs {
		ids[id] = true
	}
	return ids
}

func checkScenario(root, id string, row invariantRow) error {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(row.file)))
	if err != nil {
		return fmt.Errorf("trace: %s scenario: %w", id, err)
	}
	if !strings.Contains(string(data), "func "+row.test+"(") {
		return fmt.Errorf("trace: %s scenario %s missing", id, row.test)
	}
	return nil
}
