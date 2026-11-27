package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/spawn-controller/internal/backend"
	"github.com/letya999/h-hub/services/spawn-controller/internal/worker"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/log"
)

func reapWorkerEffect(s *Server, ctx context.Context, f fsm.OutEffect) error {
	if err := s.workers.Reap(ctx, f, func(ctx context.Context, w worker.Record) (bool, error) {
		absent, err := s.deps.Docker.StopWorker(ctx, backend.WorkerRef{Key: w.ID, Generation: w.Generation})
		if err == nil && absent {
			err = clearSkillWorkerTree(s, ctx, w)
		}
		return absent, err
	}); err != nil {
		return fmt.Errorf("reap generation: %w", err)
	}
	return nil
}

func reconcileWorkers(s *Server, ctx context.Context, l *log.L) {
	if err := s.workers.Sweep(ctx); err != nil {
		l.Error(ctx, "worker sweep", err)
	}
	containers, err := s.deps.Docker.Workers(ctx)
	if err != nil {
		l.Error(ctx, "worker inventory", err)
		return
	}
	for _, c := range containers {
		if err := reapUnregistered(s, ctx, l, c); err != nil {
			l.Error(ctx, "worker janitor", err, "worker", c.Key, "generation", c.Generation)
		}
		if err := freezeInactiveWorker(s, ctx, l, c); err != nil {
			l.Error(ctx, "worker freeze", err, "worker", c.Key, "generation", c.Generation)
		}
	}
}

// freezeInactiveWorker pauses leased workers with no lease activity for
// two minutes and reclaims their anonymous memory. Frozen sessions keep
// their state at near-zero memory cost; the next claim wakes them.
func freezeInactiveWorker(s *Server, ctx context.Context, l *log.L, c backend.WorkerRef) error {
	w, err := s.workers.Lookup(ctx, c.Key)
	if err != nil || !w.OwnsGeneration(c.Generation) || w.State != "leased" {
		return nil //nolint:nilerr // absent or foreign workers are the janitor's concern
	}
	deadline := w.Deadline()
	if deadline.IsZero() || time.Since(deadline.Add(-worker.LeaseTTL())) < 2*time.Minute {
		return nil
	}
	paused, err := s.deps.Docker.Freezer().WorkerPaused(ctx, c)
	if err != nil || paused {
		return nil //nolint:nilerr // already frozen or uninspectable
	}
	active, err := workerRunningSession(s, ctx, w)
	if err != nil {
		return fmt.Errorf("inspect worker activity: %w", err)
	}
	if active {
		return nil
	}
	if err := s.deps.Docker.Freezer().PauseWorker(ctx, c); err != nil {
		return fmt.Errorf("freeze worker: %w", err)
	}
	if err := s.deps.Docker.Freezer().ReclaimWorker(ctx, c); err != nil {
		l.Error(ctx, "worker memory reclaim", err, "worker", c.Key)
	}
	l.Info(ctx, "worker frozen", "worker", c.Key, "generation", c.Generation)
	return nil
}

func workerRunningSession(s *Server, ctx context.Context, w worker.Record) (bool, error) {
	token := workerToken(s.deps.SelfKey, w.Generation)
	peer := wv1.NewHTTPClient(wv1.SocketPath(w.Slot), token, 1500*time.Millisecond)
	var list wv1.ListResp
	if err := peer.DoLimit(ctx, httpapi.Call{Method: http.MethodPost, Path: wv1.ListPath,
		Req: struct{}{}, Resp: &list, Key: "freeze-probe-" + w.Generation, Limit: 64 << 10}); err != nil {
		return false, fmt.Errorf("list worker sessions: %w", err)
	}
	for _, sess := range list.Sessions {
		if sess.Active {
			return true, nil
		}
	}
	return false, nil
}

func reapUnregistered(s *Server, ctx context.Context, l *log.L, c backend.WorkerRef) error {
	w, err := s.workers.Lookup(ctx, c.Key)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read registered worker: %w", err)
	}
	if w.OwnsGeneration(c.Generation) {
		return nil
	}
	absent, err := s.deps.Docker.StopWorker(ctx, c)
	if absent {
		l.Info(ctx, "orphan worker removed", "worker", c.Key, "generation", c.Generation, "reason", "missing generation")
	}
	if err != nil {
		return fmt.Errorf("remove orphan worker: %w", err)
	}
	if !absent {
		return errors.New("orphan worker remains present")
	}
	return nil
}
