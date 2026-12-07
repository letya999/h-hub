package gates

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	docsMaxWords = 20069
	adrMaxFiles  = 56
	docsMaxLine  = 208
)

var sectionADRs = []string{
	"connector-catalog", "connector-recipe-source", "credential-intake", "credential-lifecycle",
	"remote-mcp-oauth", "connector-plane", "command-recipes", "decision-records", "line-budget-ratchet",
}

var (
	tableDivider = regexp.MustCompile(`^ {0,3}\|(?:\s*:?-+:?\s*\|)+\s*$`)
	tableLine    = regexp.MustCompile(`^ {0,3}\|.*\|\s*$`)
	fenceToken   = regexp.MustCompile("^ {0,3}(\u0060{3,}|~{3,})")
)

// DocsBudget checks the word and ADR ceilings and the form of decision records.
func DocsBudget(root string) error {
	required := map[string]bool{
		"AGENTS.md": true, "docs/ownership.md": true,
		"docs/passports.md": true, "docs/pitfalls.md": true, "docs/proof.md": true,
		"docs/threat-model.md": true, "docs/vision.md": true,
	}
	words, adrs, err := countDocs(root, required)
	if err != nil {
		return err
	}
	for name := range required {
		return fmt.Errorf("docs-budget: missing %s", name)
	}
	switch {
	case adrs > adrMaxFiles:
		return fmt.Errorf("docs-budget: more than %d ADRs", adrMaxFiles)
	case words > docsMaxWords:
		return fmt.Errorf("docs-budget: %d words, max %d", words, docsMaxWords)
	}
	return nil
}

func countDocs(root string, required map[string]bool) (int, int, error) {
	words, adrs := 0, 0
	err := walk(root, func(rel string, entry fs.DirEntry) error {
		group, name, _ := strings.Cut(rel, "/")
		switch {
		case entry.IsDir() || rel == "adr/.gitkeep":
			return nil
		case required[rel]:
			delete(required, rel)
		case group == "adr" && adrFileRe.MatchString(name):
			adrs++
		case group == "adr" || group == "docs":
			return fmt.Errorf("docs-budget: unexpected document %s", rel)
		default:
			return nil
		}
		n, err := readDocument(root, rel)
		words += n
		return err
	})
	return words, adrs, err
}

func readDocument(root, rel string) (int, error) {
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		return 0, fmt.Errorf("docs-budget: %w", err)
	}
	body := string(data)
	return len(strings.Fields(body)), checkDocumentShape(rel, body)
}

func checkDocumentShape(rel, body string) error {
	fence, table := "", false
	headings := map[string]bool{}
	lines := strings.Split(body+"\n", "\n")
	for i, line := range lines[:len(lines)-1] {
		match := fenceToken.FindStringSubmatch(line)
		switch {
		case match != nil:
			fence = nextFence(fence, match[1], line)
			table = false
		case fence != "":
			table = false
		case tableLine.MatchString(line):
			table = table || tableDivider.MatchString(lines[i+1])
		default:
			table = false
			headings[strings.TrimRight(line, "\r \t")] = true
		}
		if utf8.RuneCountInString(strings.TrimSuffix(line, "\r")) > docsMaxLine && !table {
			return fmt.Errorf("docs-budget: %s has a line over %d characters", rel, docsMaxLine)
		}
	}
	return checkADRSections(rel, headings)
}

func nextFence(open, marker, line string) string {
	switch {
	case open == "":
		return marker
	case strings.HasPrefix(marker, open) && strings.TrimSpace(line) == marker:
		return ""
	default:
		return open
	}
}

func checkADRSections(rel string, headings map[string]bool) error {
	if adr := adrFileRe.FindStringSubmatch(filepath.Base(rel)); strings.HasPrefix(rel, "adr/") && adr != nil && slices.Contains(sectionADRs, adr[1]) {
		for _, heading := range []string{"Context", "Decision", "Owner decisions", "Invariants", "Rejected"} {
			if !headings["## "+heading] {
				return fmt.Errorf("docs-budget: %s needs section %s", rel, heading)
			}
		}
	}
	return nil
}
