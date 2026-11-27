package svc

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"gopkg.in/yaml.v3"
)

const (
	maxSkillFiles = sv1.MaxSkillFiles
	maxSkillFile  = sv1.MaxSkillFile
	maxSkillTree  = sv1.MaxSkillTree
	maxSkillDoc   = 64 << 10
	ownSkillRoot  = "/skills"
)

type skillTree map[string][]byte
type skillSources map[string]map[string]string

var (
	skillWrites sync.Mutex
)

func (s *skillSources) UnmarshalJSON(raw []byte) error {
	var sources map[string]json.RawMessage
	if err := json.Unmarshal(raw, &sources); err != nil {
		return fmt.Errorf("decode skill sources: %w", err)
	}
	out := make(skillSources, len(sources))
	for name, source := range sources {
		var files map[string]string
		if err := json.Unmarshal(source, &files); err != nil {
			var body string
			if e := json.Unmarshal(source, &body); e != nil {
				return fileRefusal("err.skill-format")
			}
			doc, err := wrapSkillText(name, body)
			if err != nil {
				return err
			}
			files = map[string]string{sv1.SkillFile: doc}
		}
		out[name] = files
	}
	*s = out
	return nil
}

func wrapSkillText(name, body string) (string, error) {
	description := name
	for line := range strings.Lines(body) {
		if line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#")); line != "" {
			runes := []rune(line)
			description = string(runes[:min(len(runes), 120)])
			break
		}
	}
	head, err := yaml.Marshal(sv1.SkillMetadata{Name: name, Description: description})
	if err != nil {
		return "", fmt.Errorf("encode skill frontmatter: %w", err)
	}
	return "---\n" + string(head) + "---\n\n" + body, nil
}

func sourceTree(files map[string]string) skillTree {
	tree := make(skillTree, len(files))
	for p, data := range files {
		tree[p] = []byte(data)
	}
	return tree
}

func skillEntry(name string, tree skillTree) (sv1.SkillEntry, error) {
	return skillEntryFrom(name, tree, false)
}

func skillEntryFrom(name string, tree skillTree, harness bool) (sv1.SkillEntry, error) {
	var entry sv1.SkillEntry
	meta, err := parseSkillDoc(name, tree[sv1.SkillFile], harness)
	if err != nil {
		return entry, err
	}
	if err := validateSkillTree(tree); err != nil {
		return entry, err
	}
	if _, err := skillSlots(tree, ""); err != nil {
		return entry, err
	}
	raw, err := json.Marshal(tree)
	if err != nil {
		return entry, fmt.Errorf("encode skill revision: %w", err)
	}
	return sv1.SkillEntry{SkillMetadata: meta, Revision: fmt.Sprintf("%x", sha256.Sum256(raw))}, nil
}

func parseSkillDoc(name string, raw []byte, harness bool) (sv1.SkillMetadata, error) {
	var meta sv1.SkillMetadata
	if !sv1.ValidSkillName(name) || len(raw) > maxSkillDoc || !utf8.Valid(raw) {
		return meta, fileRefusal("err.skill-format")
	}
	front := sv1.SkillFrontmatter(raw)
	if err := decodeSkillMetadata(front, &meta, harness); err != nil {
		return meta, fileRefusal("err.skill-format")
	}
	if !sv1.ValidSkillMetadata(name, meta) {
		return meta, fileRefusal("err.skill-format")
	}
	return meta, nil
}

func validateSkillTree(tree skillTree) error {
	if len(tree) == 0 || len(tree) > maxSkillFiles {
		return fileRefusal("err.skill-limit")
	}
	total := 0
	for _, p := range slices.Sorted(maps.Keys(tree)) {
		body := tree[p]
		total += len(body)
		if !sv1.ValidSkillPath(p) || len(body) > maxSkillFile || total > maxSkillTree {
			return fileRefusal("err.skill-limit")
		}
		for parent := path.Dir(p); parent != "."; parent = path.Dir(parent) {
			if _, exists := tree[parent]; exists {
				return fileRefusal("err.skill-format")
			}
		}
		if err := scanSkillFile(p, body); err != nil {
			return err
		}
	}
	return nil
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
	if !text && (file == sv1.SkillFile || strings.HasPrefix(file, "scripts/")) {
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

func decodeSkillMetadata(head []byte, meta *sv1.SkillMetadata, harness bool) error {
	if !harness {
		if err := yaml.Unmarshal(head, meta); err != nil {
			return fmt.Errorf("decode skill metadata: %w", err)
		}
		return nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(head, &doc); err != nil {
		return fmt.Errorf("decode vendor skill: %w", err)
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return fileRefusal("err.skill-format")
	}
	m := doc.Content[0].Content
	for i := 0; i < len(m); i += 2 {
		if m[i].Value == "metadata" {
			if err := vendorMetadata(m[i+1]); err != nil {
				return err
			}
		}
	}
	if err := doc.Decode(meta); err != nil {
		return fmt.Errorf("decode vendor metadata: %w", err)
	}
	return nil
}

func vendorMetadata(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return nil
	}
	fields := node.Content
	for j := 1; j < len(fields); j += 2 {
		if fields[j].Kind == yaml.ScalarNode {
			continue
		}
		raw, err := yaml.Marshal(fields[j])
		if err != nil {
			return fmt.Errorf("encode vendor metadata value: %w", err)
		}
		fields[j] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: string(raw)}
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
