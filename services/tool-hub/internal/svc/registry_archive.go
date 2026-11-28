package svc

import (
	"fmt"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

func unzipSkill(raw []byte) (skillTree, error) {
	name, tree, err := thv1.DecodeSkillZIP(raw)
	if err != nil {
		return nil, fmt.Errorf("decode skill package archive: %w", err)
	}
	if _, err := skillEntry(name, tree); err != nil {
		return nil, err
	}
	return tree, nil
}
