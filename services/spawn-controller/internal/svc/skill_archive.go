package svc

import (
	"fmt"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
)

func unzipSkill(raw []byte) (skillTree, error) {
	name, tree, err := sv1.DecodeSkillZIP(raw)
	if err != nil {
		return nil, fmt.Errorf("decode skill package archive: %w", err)
	}
	if _, err := skillEntry(name, tree); err != nil {
		return nil, err
	}
	return tree, nil
}
