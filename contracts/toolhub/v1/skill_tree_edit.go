package v1

import (
	"bytes"
	"encoding/base64"
	"maps"
	"slices"
	"strings"

	herrors "github.com/letya999/h-hub/shared/errors"
)

func EditSkillTree(tree map[string][]byte, change SkillEdit) error {
	if !ValidSkillPath(change.Path) {
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	old, exists := tree[change.Path]
	switch change.Action {
	case "remove":
		if !exists {
			return herrors.New(herrors.CodeNotFound, "err.not-found")
		}
		delete(tree, change.Path)
	case "move":
		if _, taken := tree[change.Source]; !exists || taken || !ValidSkillPath(change.Source) {
			return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		tree[change.Source] = old
		delete(tree, change.Path)
	case "edit":
		return replaceSkillText(tree, change)
	case "write":
		if change.Content == nil {
			return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		data, err := skillEditContent(change)
		if err != nil {
			return err
		}
		tree[change.Path] = data
	}
	return nil
}

func replaceSkillText(tree map[string][]byte, change SkillEdit) error {
	old := string(tree[change.Path])
	if change.Content == nil || change.Before == "" || strings.Count(old, change.Before) != 1 {
		return herrors.New(herrors.CodeInvalid, "err.workspace-edit")
	}
	tree[change.Path] = []byte(strings.Replace(old, change.Before, *change.Content, 1))
	return nil
}

func skillEditContent(change SkillEdit) ([]byte, error) {
	if change.Encoding == "" || change.Encoding == "text" {
		return []byte(*change.Content), nil
	}
	if change.Encoding != "base64" {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	data, err := base64.StdEncoding.DecodeString(*change.Content)
	if err != nil {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return data, nil
}

func SkillHasScripts(tree map[string][]byte) bool {
	for p := range tree {
		if strings.HasPrefix(p, "scripts/") || p == "hhub.skill.yaml" {
			return true
		}
	}
	return false
}

func DiffSkillFiles(before, after map[string][]byte) []string {
	names := map[string][]byte{}
	maps.Copy(names, before)
	maps.Copy(names, after)
	changed := []string{}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		old, was := before[name]
		new, exists := after[name]
		if was != exists || !bytes.Equal(old, new) {
			changed = append(changed, name)
		}
	}
	return changed
}
