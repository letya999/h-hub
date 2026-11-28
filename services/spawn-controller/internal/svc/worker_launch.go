package svc

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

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
	launch, err := workerLaunch(s, ctx, w)
	if err != nil {
		return err
	}
	if _, err := s.deps.Docker.CreateAndStartWorker(ctx, launch); err != nil {
		return fmt.Errorf("start worker container: %w", err)
	}
	token := workerToken(s.deps.SelfKey, w.Generation)
	if err := s.deps.Docker.InstallWorkerToken(ctx, launch.Ref, token); err != nil {
		return fmt.Errorf("install worker generation token: %w", err)
	}
	if err := s.deps.Docker.InstallHardening(ctx, launch.Ref, hardeningPolicy(launch.Workspace)); err != nil {
		return fmt.Errorf("install worker hardening policy: %w", err)
	}
	if err := workerSkillCredentials(s, ctx, w, launch.Ref); err != nil {
		return err
	}
	if err := s.deps.Docker.ProbeWorker(ctx, launch.Ref, token); err != nil {
		return fmt.Errorf("probe worker readiness: %w", err)
	}
	return nil
}

func workerLaunch(s *Server, ctx context.Context, w worker.Record) (backend.WorkerLaunch, error) {
	var out backend.WorkerLaunch
	p, ok := s.deps.WorkerPolicy.Profiles[w.Profile]
	if !ok || p.Image != w.Image {
		return out, herrors.ErrStale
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
	mounts, err := prepareWorkspace(s.deps.Storage.Workspace.Path, sp.id, doc.Workspace)
	if err != nil {
		return out, err
	}
	mounts, err = skillWorkerTree(s, ctx, w, skillWorkerMounts(doc, w.Scope, mounts))
	if err != nil {
		return out, err
	}
	return backend.WorkerLaunch{Ref: backend.WorkerRef{Key: w.ID, Generation: w.Generation},
		Profile: p, WorkspaceVol: s.deps.Storage.Workspace.Volume, Workspace: mounts, Slot: w.Slot}, nil
}

func workerToken(key []byte, generation string) string {
	tag := hmac.New(sha256.New, key)
	tag.Write([]byte("hhub.worker.generation\x00" + generation))
	return hex.EncodeToString(tag.Sum(nil))
}

// hardeningPolicy renders the Landlock workspace layout for cellinit:
// read-write mounts are the only writable workspace paths; read-only
// mounts stay reachable but immutable.
func hardeningPolicy(mounts []backend.WorkspaceMount) string {
	policy := struct {
		RO []string `json:"ro"`
		RW []string `json:"rw"`
	}{RO: []string{}, RW: []string{"/workspace"}}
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
