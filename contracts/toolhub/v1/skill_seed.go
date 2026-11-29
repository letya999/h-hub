package v1

import (
	"encoding/json"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

func DecodeSkillSeeds(raw []byte) (map[string]map[string][]byte, error) {
	var sources map[string]json.RawMessage
	if err := json.Unmarshal(raw, &sources); err != nil {
		return nil, fmt.Errorf("decode skill sources: %w", err)
	}
	out := make(map[string]map[string][]byte, len(sources))
	for name, source := range sources {
		var files map[string]string
		if err := json.Unmarshal(source, &files); err != nil {
			var body string
			if e := json.Unmarshal(source, &body); e != nil {
				return nil, packageRefusal("err.skill-format")
			}
			doc, err := WrapSkillText(name, body)
			if err != nil {
				return nil, err
			}
			files = map[string]string{SkillFile: doc}
		}
		out[name] = sourceTree(files)
	}
	return out, nil
}

func WrapSkillText(name, body string) (string, error) {
	description := name
	for line := range strings.Lines(body) {
		if line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#")); line != "" {
			runes := []rune(line)
			description = string(runes[:min(len(runes), 120)])
			break
		}
	}
	head, err := yaml.Marshal(SkillMetadata{Name: name, Description: description})
	if err != nil {
		return "", fmt.Errorf("encode skill frontmatter: %w", err)
	}
	return "---\n" + string(head) + "---\n\n" + body, nil
}

func sourceTree(files map[string]string) map[string][]byte {
	tree := make(map[string][]byte, len(files))
	for p, data := range files {
		tree[p] = []byte(data)
	}
	return tree
}
