package v1

import (
	"io/fs"
	"path"
	"regexp"
	"strings"
)

type SkillRun struct {
	Name     string `json:"name"`
	Revision string `json:"revision"`
	Script   string `json:"script"`
}

var packageName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
var packageRevision = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (s SkillRun) Validate() error {
	if len(s.Name) > 64 || !packageName.MatchString(s.Name) || !packageRevision.MatchString(s.Revision) ||
		!fs.ValidPath(s.Script) || strings.ContainsAny(s.Script, "\\:\x00") || len(s.Script) > 240 ||
		!strings.HasPrefix(s.Script, "scripts/") || s.Interpreter() == "" {
		return invalidSlot("skill")
	}
	return nil
}

func (s SkillRun) Interpreter() string {
	switch path.Ext(s.Script) {
	case ".sh":
		return "/bin/sh"
	case ".bash":
		return "/bin/bash"
	case ".py":
		return "/usr/bin/python3"
	case ".js", ".mjs", ".cjs":
		return "/usr/bin/node"
	default:
		return ""
	}
}
