package gates

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	destructiveRe = regexp.MustCompile(`(?i)\bDROP\b|\bRENAME\b|\bSET\s+NOT\s+NULL\b|\bALTER\s+(COLUMN\s+\w+\s+)?TYPE\b`)
	contractRe    = regexp.MustCompile(`contract-of:\s*(\S+)`)
	fsmStateRe    = regexp.MustCompile(`(?im)^(CREATE TABLE (?:IF NOT EXISTS )?(?:fsm_machines|\{\{schema\}\}\.machines) \(\r?\n[ \t]+kind text not null,\r?\n[ \t]+id text not null,\r?\n)[ \t]+state text not null,\r?$`)
	stateColRe    = regexp.MustCompile(`(?i)\b(state|status)\b["\x60\]]?\s+(text|varchar|int|integer|bigint|smallint|boolean|jsonb|timestamptz|timestamp)\b`)
)

// MigLint is the expand/contract migration linter (rule 30): no down
// migrations; DROP/RENAME/type change/SET NOT NULL needs a
// `contract-of: <tag>` marker naming an already published tag; domain
// tables carry no state/status columns (state lives in fsm.machines).
func MigLint(root string) error {
	tags, err := publishedTags(root)
	if err != nil {
		return err
	}
	return walk(root, func(rel string, d fs.DirEntry) error {
		if d.IsDir() || !hasExt(rel, ".sql") {
			return nil
		}
		return lintSQL(root, rel, tags)
	})
}

func lintSQL(root, rel string, tags map[string]bool) error {
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		return fmt.Errorf("miglint: read %s: %w", rel, err)
	}
	if strings.Contains(strings.ToLower(filepath.Base(rel)), "down") {
		return fmt.Errorf("miglint: %s: down migrations do not exist", rel)
	}
	body := string(data)
	if destructiveRe.MatchString(body) {
		if err := contractOf(body, tags); err != nil {
			return fmt.Errorf("miglint: %s: %w", rel, err)
		}
	}
	if rel == "shared/fsm/schema.sql" || strings.HasPrefix(rel, "services/credential-broker/internal/svc/migrations/") {
		body = fsmStateRe.ReplaceAllString(body, "$1")
	}
	if stateColRe.MatchString(body) {
		return fmt.Errorf("miglint: %s: state/status column outside fsm schema", rel)
	}
	return nil
}

func contractOf(body string, tags map[string]bool) error {
	m := contractRe.FindStringSubmatch(body)
	if m == nil {
		return fmt.Errorf("destructive operation without contract-of marker")
	}
	if !tags[m[1]] {
		return fmt.Errorf("contract-of %s is not a published tag", m[1])
	}
	return nil
}

// publishedTags lists git tags; a tags.txt file overrides (fixtures).
func publishedTags(root string) (map[string]bool, error) {
	out := map[string]bool{}
	data, readErr := os.ReadFile(filepath.Join(root, "tags.txt"))
	labels := string(data)
	if readErr != nil {
		if _, err := os.Stat(filepath.Join(root, ".git")); os.IsNotExist(err) {
			return out, nil
		}
		var err error
		if labels, err = gitOut(root, "tag", "-l"); err != nil {
			return nil, fmt.Errorf("published tags: %w", err)
		}
	}
	for _, tag := range strings.Fields(labels) {
		out[tag] = true
	}
	return out, nil
}
