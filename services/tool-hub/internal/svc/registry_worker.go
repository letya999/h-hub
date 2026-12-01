package svc

import (
	"context"
	"fmt"
	"slices"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"gopkg.in/yaml.v3"
)

func authorizeRegistrySkillRun(s *Server, ctx context.Context, scope thv1.SkillInventoryReq, skill wv1.SkillRun) error {
	if err := skill.Validate(); err != nil {
		return fmt.Errorf("skill run scope: %w", err)
	}
	spec, err := registrySkillScope(s, ctx, scope)
	if err != nil {
		return err
	}
	item, err := selectedWorkerSkill(ctx, s.db, skillSpace{id: scope.Space, volume: s.deps.SkillProjectionsDir}, skill)
	if err != nil {
		return err
	}
	slots, err := skillSlots(item.tree, skill.Script)
	if err != nil {
		return err
	}
	if !permitsSkillRun(spec.Grants.Allow, len(slots) > 0) {
		return herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return nil
}

func permitsSkillRun(grants []string, needsCredentials bool) bool {
	return slices.Contains(grants, "terminal.exec") && slices.Contains(grants, "skills.read") &&
		(!needsCredentials || slices.Contains(grants, "skills.use_credentials"))
}

type skillCredentialManifest struct {
	Scripts map[string]struct {
		Credentials []string `yaml:"credentials"`
	} `yaml:"scripts"`
}

func skillSlots(tree skillTree, entry string) ([]string, error) {
	body, exists := tree["hhub.skill.yaml"]
	if !exists {
		return nil, nil
	}
	var manifest skillCredentialManifest
	if err := yaml.Unmarshal(body, &manifest); err != nil {
		return nil, fileRefusal("err.skill-format")
	}
	for script, recipe := range manifest.Scripts {
		if !validSkillRecipe(tree, script, recipe.Credentials) {
			return nil, fileRefusal("err.skill-format")
		}
	}
	return manifest.Scripts[entry].Credentials, nil
}

func validSkillRecipe(tree skillTree, script string, slots []string) bool {
	if !thv1.ValidSkillPath(script) || len(tree[script]) == 0 || len(slots) > 16 {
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

func selectedWorkerSkill(ctx context.Context, db skillQueryer, space skillSpace, skill wv1.SkillRun) (storedSkill, error) {
	item, err := effectiveSkill(ctx, db, space, skill.Name)
	if err != nil {
		return item, err
	}
	if item.entry.Revision != skill.Revision {
		return item, herrors.ErrStale
	}
	if _, exists := item.tree[skill.Script]; !exists {
		return item, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	return item, nil
}
