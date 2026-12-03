package gates

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/letya999/h-hub/internal/descriptor"
	"gopkg.in/yaml.v3"
)

type ownedItem struct {
	kind string
	name string
}

type ownershipMap struct {
	owners map[ownedItem]string
	target map[ownedItem]string
}

var tableDDL = regexp.MustCompile(`(?im)^\s*CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?"?([a-z_][a-z0-9_.]*)"?\s*\(`)
var tableRenameDDL = regexp.MustCompile(`(?im)^\s*ALTER\s+TABLE\s+"?[a-z_][a-z0-9_.]*"?\s+RENAME\s+TO\s+"?([a-z_][a-z0-9_]*)"?\s*;`)

// OwnershipCoverage checks that the repository inventory and ownership map agree.
func OwnershipCoverage(root string) error {
	ownership, err := readOwnership(root)
	if err != nil {
		return err
	}
	expected, err := inventory(root, ownership)
	if err != nil {
		return err
	}
	var mismatches []error
	for item, owner := range expected {
		got := ownership.owners[item]
		if got == "" && item.kind == "volume" {
			got = ownership.target[item]
		}
		if got == "" || (owner != "" && got != owner) {
			mismatches = append(mismatches,
				fmt.Errorf("ownership: %s %s has owner %q, expected %q", item.kind, item.name, got, owner))
		}
	}
	for item := range ownership.owners {
		if _, exists := expected[item]; !exists && item.kind != "concept" {
			mismatches = append(mismatches, fmt.Errorf("ownership: %s %s has no source", item.kind, item.name))
		}
	}
	return errors.Join(mismatches...)
}

func inventory(root string, ownership ownershipMap) (map[ownedItem]string, error) {
	f, err := readDeployment(root)
	if err != nil {
		return nil, err
	}
	expected := map[ownedItem]string{}
	for _, volume := range f.Volumes {
		expected[ownedItem{"volume", volume.Name}] = ""
	}
	err = walk(root, func(rel string, entry fs.DirEntry) error {
		if entry.IsDir() {
			return nil
		}
		return inventoryFile(root, rel, ownership, expected)
	})
	return expected, err
}

func inventoryFile(root, rel string, ownership ownershipMap, expected map[ownedItem]string) error {
	path := strings.Split(rel, "/")
	switch path[0] {
	case "services":
		if len(path) >= 4 && path[len(path)-2] == "migrations" && strings.HasSuffix(rel, ".sql") {
			return inventoryTables(root, rel, path[1], expected)
		}
	case "cmd":
		if len(path) == 3 && path[2] == "main.go" {
			expected[ownedItem{"binary", path[1]}] = path[1]
		}
	case "contracts":
		if contract := contractFile(rel); contract != "" {
			return inventoryContract(root, rel, contract, ownership, expected)
		}
	}
	return nil
}

func readDeployment(root string) (*descriptor.File, error) {
	file := filepath.Join(root, "deploy", "descriptor.yaml")
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read deployment: %w", err)
	}
	var f descriptor.File
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("decode deployment: %w", err)
	}
	return &f, nil
}

func inventoryTables(root, rel, owner string, expected map[ownedItem]string) error {
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		return fmt.Errorf("read migration %s: %w", rel, err)
	}
	for _, m := range tableDDL.FindAllStringSubmatch(string(data), -1) {
		expected[ownedItem{"table", owner + "." + m[1]}] = owner
	}
	for _, m := range tableRenameDDL.FindAllStringSubmatch(string(data), -1) {
		expected[ownedItem{"table", owner + "." + m[1]}] = owner
	}
	return nil
}

func readOwnership(root string) (ownershipMap, error) {
	data, err := os.ReadFile(filepath.Join(root, "docs", "ownership.md"))
	if err != nil {
		return ownershipMap{}, fmt.Errorf("ownership: %w", err)
	}
	return parseOwnership(string(data))
}

func parseOwnership(body string) (ownershipMap, error) {
	m := ownershipMap{owners: map[ownedItem]string{}, target: map[ownedItem]string{}}
	headings := map[string]bool{}
	owner := ""
	for i, line := range strings.Split(body, "\n") {
		if heading, ok := strings.CutPrefix(line, "## "); ok {
			owner = strings.TrimSpace(heading)
			headings[owner] = true
			continue
		}
		if err := readOwnedRow(m, owner, markdownCells(line)); err != nil {
			return m, fmt.Errorf("ownership line %d: %w", i+1, err)
		}
	}
	return m, checkOwnershipRows(m, headings)
}

func readOwnedRow(m ownershipMap, owner string, fields []string) error {
	switch len(fields) {
	case 2:
		if owner == "Concepts" && fields[0] != "Concept" && fields[0] != "---" {
			return addOwned(m.owners, "concept", fields[0], fields[1])
		}
	case 3:
		switch fields[0] {
		case "target":
			return addOwned(m.target, fields[1], fields[2], owner)
		case "built", "retired":
			return addOwned(m.owners, fields[1], fields[2], owner)
		}
	}
	return nil
}

func checkOwnershipRows(m ownershipMap, headings map[string]bool) error {
	for item := range m.target {
		if m.owners[item] != "" {
			return fmt.Errorf("ownership: %s %s has built and target owners", item.kind, item.name)
		}
	}
	for item, owner := range m.owners {
		if item.kind == "concept" && !headings[owner] {
			return fmt.Errorf("ownership: %s has unknown owner %s", item.name, owner)
		}
	}
	return nil
}

func addOwned(items map[ownedItem]string, kind, names, owner string) error {
	for _, name := range strings.Split(names, ",") {
		name = strings.Trim(strings.TrimSpace(name), "`")
		if kind == "table" && !strings.Contains(name, ".") {
			name = owner + "." + name
		}
		item := ownedItem{kind, name}
		if name == "" || owner == "" || items[item] != "" {
			return fmt.Errorf("invalid or duplicate owner for %s %s", kind, name)
		}
		items[item] = owner
	}
	return nil
}

func markdownCells(line string) []string {
	line = strings.TrimSpace(line)
	if len(line) < 2 || line[0] != '|' || line[len(line)-1] != '|' {
		return nil
	}
	cells := strings.Split(line[1:len(line)-1], "|")
	for i := range cells {
		cells[i] = strings.TrimSpace(cells[i])
	}
	return cells
}
