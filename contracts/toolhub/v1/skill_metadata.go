package v1

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const MaxSkillDocument = 64 << 10

// ParseSkillMetadata reads a bounded SKILL.md header. Bundled vendor metadata permits YAML values.
func ParseSkillMetadata(name string, raw []byte, harness bool) (SkillMetadata, error) {
	var meta SkillMetadata
	if !ValidSkillName(name) || len(raw) > MaxSkillDocument || !utf8.Valid(raw) {
		return meta, packageRefusal("err.skill-format")
	}
	front := SkillFrontmatter(raw)
	if err := decodeSkillMetadata(front, &meta, harness); err != nil {
		return meta, packageRefusal("err.skill-format")
	}
	if !ValidSkillMetadata(name, meta) {
		return meta, packageRefusal("err.skill-format")
	}
	return meta, nil
}

func decodeSkillMetadata(head []byte, meta *SkillMetadata, harness bool) error {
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
		return packageRefusal("err.skill-format")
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

// ValidateSkillTree checks only the structural constraints of the wire package.
func ValidateSkillTree(tree map[string][]byte) error {
	if len(tree) == 0 || len(tree) > MaxSkillFiles {
		return packageRefusal("err.skill-limit")
	}
	total := 0
	for _, p := range slices.Sorted(maps.Keys(tree)) {
		body := tree[p]
		total += len(body)
		if !ValidSkillPath(p) || len(body) > MaxSkillFile || total > MaxSkillTree {
			return packageRefusal("err.skill-limit")
		}
		for parent := path.Dir(p); parent != "."; parent = path.Dir(parent) {
			if _, exists := tree[parent]; exists {
				return packageRefusal("err.skill-format")
			}
		}
	}
	return nil
}

// SkillTreeDigest preserves the released byte identity of every path and its complete data.
func SkillTreeDigest(tree map[string][]byte) (string, error) {
	raw, err := json.Marshal(tree)
	if err != nil {
		return "", fmt.Errorf("encode skill file tree: %w", err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func InspectSkillOrigin(name, origin string, tree map[string][]byte) (SkillEntry, error) {
	entry, err := InspectSkill(name, tree, strings.HasPrefix(origin, "harness-"))
	entry.Origin = origin
	return entry, err
}
