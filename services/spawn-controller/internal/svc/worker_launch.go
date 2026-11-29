package svc

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/spawn-controller/internal/backend"
	"github.com/letya999/h-hub/services/spawn-controller/internal/worker"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
)

func startWorkerEffect(s *Server, ctx context.Context, f fsm.OutEffect) error {
	if err := s.workers.Start(ctx, f, func(ctx context.Context, w worker.Record) error {
		return startWorker(s, ctx, w)
	}); err != nil {
		return fmt.Errorf("start worker intent: %w", err)
	}
	return nil
}

func startWorker(s *Server, ctx context.Context, w worker.Record) error {
	plan, err := workerLaunch(s, ctx, w)
	if err != nil {
		return err
	}
	launch := plan.launch
	if _, err := s.deps.Docker.CreateAndStartWorker(ctx, launch); err != nil {
		return fmt.Errorf("start worker container: %w", err)
	}
	token := workerToken(s.deps.SelfKey, w.Generation)
	if err := s.deps.Docker.InstallWorkerToken(ctx, launch.Ref, token); err != nil {
		return fmt.Errorf("install worker generation token: %w", err)
	}
	if err := s.deps.Docker.InstallHardening(ctx, launch.Ref, workerHardening(launch)); err != nil {
		return fmt.Errorf("install worker hardening policy: %w", err)
	}
	if recipe := launch.Profile.OCI; recipe != nil && recipe.Executor == "cli" {
		if err := deliverCLI(s, ctx, w, recipe); err != nil {
			return err
		}
	}
	if len(plan.lease.slots) > 0 {
		if err := deliverSkillCredentials(s, ctx, w, launch.Ref, plan.lease); err != nil {
			return err
		}
	}
	if err := s.deps.Docker.ProbeWorker(ctx, launch.Ref, token); err != nil {
		return fmt.Errorf("probe worker readiness: %w", err)
	}
	return nil
}

type workerPlan struct {
	launch backend.WorkerLaunch
	grants []string
	lease  skillLease
}

func launchProfile(s *Server, ctx context.Context, w worker.Record) (wv1.Profile, error) {
	if w.SpecRaw == "" {
		p, ok := s.deps.WorkerPolicy.Profiles[w.Profile]
		if !ok || p.Image != w.Image {
			return wv1.Profile{}, herrors.ErrStale
		}
		return p, nil
	}
	var p wv1.Profile
	if err := json.Unmarshal([]byte(w.SpecRaw), &p); err != nil || p.Image != w.Image {
		return wv1.Profile{}, herrors.ErrStale
	}
	id, err := s.deps.Docker.ActivateOCI(ctx, p.Image)
	if err != nil {
		return wv1.Profile{}, fmt.Errorf("activate connector worker image: %w", err)
	}
	p.Image = id
	return p, nil
}

func workerLaunch(s *Server, ctx context.Context, w worker.Record) (workerPlan, error) {
	var out workerPlan
	p, err := launchProfile(s, ctx, w)
	if err != nil {
		return out, err
	}
	sp, err := getSpace(ctx, s.db, w.Owner, w.Space)
	if err != nil {
		return out, err
	}
	if staleDigest(w.Digest, sp.digest) {
		return out, herrors.ErrStale
	}
	doc, err := specPassports(sp)
	if err != nil {
		return out, err
	}
	p.Memory = min(p.Memory, memBytes(doc.Stack.Mem))
	p.CPU = min(p.CPU, nanoCPUs(doc.Stack.CPU))
	p.PIDs = min(p.PIDs, doc.Stack.Pids)
	mounts, err := prepareWorkspaceMounts(s, ctx, sp, doc)
	if err != nil {
		return out, err
	}
	if p.OCI != nil {
		mounts = skillWorkerMounts(doc, "oci", mounts)
	}
	out.grants = doc.Grants.Allow
	out.launch = backend.WorkerLaunch{Ref: backend.WorkerRef{Key: w.ID, Generation: w.Generation},
		Profile: p, Adapter: s.deps.WorkerPolicy.Profiles["terminal"].Image, WorkspaceVol: s.deps.Storage.Workspace.Volume,
		Workspace: skillWorkerMounts(doc, w.Scope, mounts), Slot: w.Slot}
	if w.Scope != "" && p.OCI == nil {
		if err := appendSkillWorker(s, ctx, w, &out); err != nil {
			return out, err
		}
	}
	return out, nil
}

func workerToken(key []byte, generation string) string {
	tag := hmac.New(sha256.New, key)
	tag.Write([]byte("hhub.worker.generation\x00" + generation))
	return hex.EncodeToString(tag.Sum(nil))
}

// hardeningPolicy renders the Landlock workspace layout for cellinit:
// read-write mounts are the only writable workspace paths; read-only
// mounts stay reachable but immutable.
func workerHardening(l backend.WorkerLaunch) string {
	if l.Profile.OCI != nil {
		return renderHardening(l.Workspace, []string{"/app"})
	}
	return hardeningPolicy(l.Workspace)
}

func hardeningPolicy(mounts []backend.WorkspaceMount) string {
	return renderHardening(mounts, []string{})
}

func renderHardening(mounts []backend.WorkspaceMount, imagePaths []string) string {
	policy := struct {
		RO []string `json:"ro"`
		RW []string `json:"rw"`
	}{RO: imagePaths, RW: []string{"/workspace"}}
	for _, m := range mounts {
		target := "/workspace" + m.Path
		if m.ReadOnly {
			policy.RO = append(policy.RO, target)
		} else {
			policy.RW = append(policy.RW, target)
		}
	}
	raw, err := json.Marshal(policy)
	if err != nil {
		return `{"ro":[],"rw":["/workspace"]}`
	}
	return string(raw)
}
