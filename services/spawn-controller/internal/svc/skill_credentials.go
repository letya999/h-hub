package svc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"slices"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/spawn-controller/internal/backend"
	"github.com/letya999/h-hub/services/spawn-controller/internal/worker"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"gopkg.in/yaml.v3"
)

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

func workerSkillCredentials(s *Server, ctx context.Context, w worker.Record, ref backend.WorkerRef) error {
	if w.Scope == "" {
		return nil
	}
	skill, err := readWorkerSkill(w.Scope)
	if err != nil {
		return err
	}
	item, err := selectedWorkerSkill(ctx, s.db, w.Space, skill)
	if err != nil {
		return err
	}
	slots, err := skillSlots(item.tree, skill.Script)
	if err != nil || len(slots) == 0 {
		return err
	}
	doc, err := getSpace(ctx, s.db, w.Owner, w.Space)
	if err != nil {
		return err
	}
	passports, err := specPassports(doc)
	if err != nil {
		return err
	}
	if staleDigest(w.Digest, doc.digest) || !slices.Contains(passports.Grants.Allow, "skills.use_credentials") {
		return herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return deliverSkillCredentials(s, ctx, w, ref, skillLease{skill: skill, slots: slots})
}

type skillLease struct {
	skill wv1.SkillRun
	slots []string
}

func deliverSkillCredentials(s *Server, ctx context.Context, w worker.Record, ref backend.WorkerRef, input skillLease) (retErr error) {
	client, err := skillBrokerClient(s, ctx)
	if err != nil {
		return err
	}
	lease, err := cv1.AcquireSkill(ctx, client, cv1.AcquireSkillReq{Owner: w.Owner, Space: w.Space, Generation: w.Generation, Call: w.Lease, Slots: input.slots,
		Skill: cv1.SkillBinding{Name: input.skill.Name, Revision: input.skill.Revision, Script: input.skill.Script}})
	if err != nil {
		return fmt.Errorf("lease for skill worker: %w", err)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if _, err := client.Revoke(closeCtx, cv1.RevokeReq{Lease: lease.Lease}); err != nil {
			retErr = errors.Join(retErr, fmt.Errorf("settle materialized skill lease: %w", err))
		}
	}()
	envelope := wv1.SkillCredentials{Scope: input.skill, Call: w.Lease, ExpiresAt: lease.ExpiresAt, Fields: lease.Fields}
	data, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Errorf("encode skill delivery: %w", err)
	}
	if err := backend.InstallSkillCredentials(s.deps.Docker, ctx, ref, string(data)); err != nil {
		return fmt.Errorf("deliver skill lease: %w", err)
	}
	return nil
}

func skillBrokerClient(s *Server, ctx context.Context) (*cv1.Client, error) {
	issuer := &idv1.Client{T: idv1.HTTP{C: httpapi.NewClient(s.deps.Identity, "")}}
	token, err := issuer.IssueServiceToken(ctx, s.sub, "credential-broker", newID("skill-broker"), s.deps.SelfKey)
	if err != nil {
		return nil, fmt.Errorf("authorize skill credential delivery: %w", err)
	}
	return &cv1.Client{T: cv1.HTTP{C: httpapi.NewClient("http://credential-broker:9000", token.Token)}}, nil
}

func validSkillRecipe(tree skillTree, script string, slots []string) bool {
	if !sv1.ValidSkillPath(script) || len(tree[script]) == 0 || len(slots) > 16 {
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
