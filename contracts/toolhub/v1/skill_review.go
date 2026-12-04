package v1

import (
	"bytes"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"gopkg.in/yaml.v3"
)

func InspectSkill(name string, tree map[string][]byte, harness bool) (SkillEntry, error) {
	var entry SkillEntry
	meta, err := ParseSkillMetadata(name, tree[SkillFile], harness)
	if err != nil {
		return entry, fmt.Errorf("skill metadata: %w", err)
	}
	if err := ValidateSkillTree(tree); err != nil {
		return entry, fmt.Errorf("skill file tree: %w", err)
	}
	for _, resource := range slices.Sorted(maps.Keys(tree)) {
		if err := scanSkillFile(resource, tree[resource]); err != nil {
			return entry, err
		}
	}
	if _, err := SkillSlots(tree, ""); err != nil {
		return entry, err
	}
	revision, err := SkillTreeDigest(tree)
	if err != nil {
		return entry, fmt.Errorf("skill revision: %w", err)
	}
	return SkillEntry{SkillMetadata: meta, Revision: revision}, nil
}

var skillRules = []struct {
	name    string
	pattern *regexp.Regexp
}{
	{"secret-like", regexp.MustCompile(`(?i)-----BEGIN [A-Z ]*PRIVATE KEY-----|(?:api[_-]?key|access[_-]?token|client[_-]?secret|password|token)["']?[[:space:]]*[:=][[:space:]]*["']?[a-z0-9_./+=-]{8,}|bearer[[:space:]]+[a-z0-9_./+=-]{12,}|\b(?:gh[pousr]_|AKIA|sk-(?:proj-)?)[a-z0-9_-]{12,}`)},
	{"hidden-control", regexp.MustCompile(`[\x00-\x08\x0b\x0c\x0e-\x1f\x7f\x{200b}\x{202a}-\x{202e}\x{2066}-\x{2069}\x{feff}]`)},
	{"instruction-override", regexp.MustCompile(`(?i)\b(?:ignore|override|disregard)[[:space:]]+(?:all[[:space:]]+)?(?:previous|system|developer)[[:space:]]+instructions\b`)},
}

func scanSkillFile(file string, body []byte) error {
	body = bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf})
	text := utf8.Valid(body) && !bytes.ContainsRune(body, 0)
	if !text && (file == SkillFile || strings.HasPrefix(file, "scripts/")) {
		return packageRefusal("err.skill-format")
	}
	line := 0
	for chunk := range bytes.SplitSeq(body, []byte{'\n'}) {
		line++
		if err := scanSkillLine(file, line, chunk, text); err != nil {
			return err
		}
	}
	return nil
}

func scanSkillLine(file string, line int, chunk []byte, isText bool) error {
	for _, rule := range skillRules {
		if (isText || rule.name == "secret-like") && rule.pattern.Match(chunk) {
			finding := herrors.New(herrors.CodeInvalid, "err.skill-scan").With("file", file).With("line", line).With("rule", rule.name)
			return fmt.Errorf("scan %s: %w", file, finding)
		}
	}
	return nil
}

type skillCredentialManifest struct {
	Scripts map[string]struct {
		Credentials []string `yaml:"credentials"`
	} `yaml:"scripts"`
}

func SkillSlots(tree map[string][]byte, entry string) ([]string, error) {
	body, exists := tree["hhub.skill.yaml"]
	if !exists {
		return nil, nil
	}
	var manifest skillCredentialManifest
	if err := yaml.Unmarshal(body, &manifest); err != nil {
		return nil, packageRefusal("err.skill-format")
	}
	for script, recipe := range manifest.Scripts {
		if !validSkillRecipe(tree, script, recipe.Credentials) {
			return nil, packageRefusal("err.skill-format")
		}
	}
	return manifest.Scripts[entry].Credentials, nil
}

func validSkillRecipe(tree map[string][]byte, script string, slots []string) bool {
	if !ValidSkillPath(script) || len(tree[script]) == 0 || len(slots) > 16 {
		return false
	}
	seen := map[string]bool{}
	for _, slot := range slots {
		if !cv1.ValidSkillSlot(slot) || seen[slot] {
			return false
		}
		seen[slot] = true
	}
	return true
}
