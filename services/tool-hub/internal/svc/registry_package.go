package svc

import (
	"sync"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

const (
	maxSkillFiles = thv1.MaxSkillFiles
	maxSkillFile  = thv1.MaxSkillFile
	maxSkillTree  = thv1.MaxSkillTree
)

type skillTree map[string][]byte

var skillWrites sync.Mutex
