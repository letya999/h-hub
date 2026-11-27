package svc

// The orphan janitor reconciles docker state against the registry:
// whatever the daemon holds without a row here is residue of a killed
// flow and gets reaped. Reaping never depends on how a test or a
// client died — the next pass observes, it does not remember.

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/letya999/h-hub/services/spawn-controller/internal/backend"
	"github.com/letya999/h-hub/shared/log"
)

func reapOrphans(ctx context.Context, db *sql.DB, docker *backend.Docker, l *log.L) error {
	containers, err := docker.ManagedContainers(ctx)
	if err != nil {
		return fmt.Errorf("list managed: %w", err)
	}
	for _, c := range containers {
		var exists bool
		runtimeID := strings.TrimPrefix(c.Runtime, "hhub-")
		if err := db.QueryRowContext(ctx,
			"SELECT EXISTS(SELECT 1 FROM runtimes WHERE id=$1)", runtimeID).Scan(&exists); err != nil {
			return fmt.Errorf("orphan registry lookup: %w", err)
		}
		if exists {
			continue
		}
		if err := docker.Remove(ctx, c.ID); err != nil {
			return fmt.Errorf("remove orphan %s: %w", c.ID, err)
		}
		l.Info(ctx, "orphan runtime removed", "container", c.ID, "reason", "missing registry row")
	}
	return reapOrphanVolumes(ctx, db, docker, l)
}

// reapOrphanVolumes removes owned volumes whose space row is gone:
// a destroy that died midway, or a killed run between the volume
// creation and the registry write. Volumes without a concrete space
// attribution never reach this decision.
func reapOrphanVolumes(ctx context.Context, db *sql.DB, docker *backend.Docker, l *log.L) error {
	volumes, err := backend.ManagedVolumes(ctx, docker)
	if err != nil {
		return fmt.Errorf("list managed volumes: %w", err)
	}
	for _, v := range volumes {
		var exists bool
		if err := db.QueryRowContext(ctx,
			"SELECT EXISTS(SELECT 1 FROM spaces WHERE id=$1)", v.Space).Scan(&exists); err != nil {
			return fmt.Errorf("orphan volume lookup: %w", err)
		}
		if exists {
			continue
		}
		if err := backend.RemoveVolume(ctx, docker, v.Name); err != nil {
			return fmt.Errorf("remove orphan volume %s: %w", v.Name, err)
		}
		l.Info(ctx, "orphan volume removed", "volume", v.Name, "reason", "missing space row")
	}
	return nil
}
