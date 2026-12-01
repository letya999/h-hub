package svc

import (
	"bytes"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const (
	maxSkillFiles = thv1.MaxSkillFiles
	maxSkillFile  = thv1.MaxSkillFile
	maxSkillTree  = thv1.MaxSkillTree
)

type skillTree map[string][]byte

var (
	skillWrites sync.Mutex
)

func skillEntry(name string, tree skillTree) (thv1.SkillEntry, error) {
	return skillEntryFrom(name, tree, false)
}

func skillEntryFrom(name string, tree skillTree, harness bool) (thv1.SkillEntry, error) {
	var entry thv1.SkillEntry
	meta, err := thv1.ParseSkillMetadata(name, tree[thv1.SkillFile], harness)
	if err != nil {
		return entry, fmt.Errorf("skill metadata: %w", err)
	}
	if err := thv1.ValidateSkillTree(tree); err != nil {
		return entry, fmt.Errorf("skill file tree: %w", err)
	}
	for _, resource := range slices.Sorted(maps.Keys(tree)) {
		if err := scanSkillFile(resource, tree[resource]); err != nil {
			return entry, err
		}
	}
	if _, err := skillSlots(tree, ""); err != nil {
		return entry, err
	}
	revision, err := thv1.SkillTreeDigest(tree)
	if err != nil {
		return entry, fmt.Errorf("skill revision: %w", err)
	}
	return thv1.SkillEntry{SkillMetadata: meta, Revision: revision}, nil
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
	if !text && (file == thv1.SkillFile || strings.HasPrefix(file, "scripts/")) {
		return fileRefusal("err.skill-format")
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
