package svc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/spawn-controller/internal/backend"
	"github.com/letya999/h-hub/services/spawn-controller/internal/worker"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

type skillLease struct {
	skill wv1.SkillRun
	slots []string
}

func deliverSkillCredentials(s *Server, ctx context.Context, w worker.Record, ref backend.WorkerRef, input skillLease) (retErr error) {
	if err := recheckSkillWorkerGrants(s, ctx, w); err != nil {
		return err
	}
	client, err := workerBrokerClient(s, ctx)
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

func workerBrokerClient(s *Server, ctx context.Context) (*cv1.Client, error) {
	issuer := &idv1.Client{T: idv1.HTTP{C: httpapi.NewClient(s.deps.Identity, "")}}
	token, err := issuer.IssueServiceToken(ctx, s.sub, "credential-broker", newID("skill-broker"), s.deps.SelfKey)
	if err != nil {
		return nil, fmt.Errorf("authorize worker credential delivery: %w", err)
	}
	return &cv1.Client{T: cv1.HTTP{C: httpapi.NewClient(s.deps.BrokerURL, token.Token)}}, nil
}

func recheckSkillWorkerGrants(s *Server, ctx context.Context, w worker.Record) error {
	space, err := getSpace(ctx, s.db, w.Owner, w.Space)
	if err != nil {
		return err
	}
	if staleDigest(w.Digest, space.digest) {
		return herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	passports, err := specPassports(space)
	if err != nil {
		return err
	}
	if err := wv1.ValidateSkillGrants(passports.Grants.Allow, true); err != nil {
		return fmt.Errorf("skill credential grants: %w", err)
	}
	return nil
}
