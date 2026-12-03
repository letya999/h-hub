package svc

import (
	"context"
	"database/sql"
	"fmt"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/spawn-controller/internal/backend"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/store"
)

func buildReviewedPackage(ctx context.Context, s *Server, lock wv1.PackageLock) (sv1.PackageImage, error) {
	if err := workerCaller(ctx); err != nil {
		return sv1.PackageImage{}, err
	}
	if err := lock.Validate(); err != nil {
		return sv1.PackageImage{}, herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err)
	}
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) (sv1.PackageImage, error) { //nolint:wrapcheck // keep package refusal codes
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, lock.Key()); err != nil {
			return sv1.PackageImage{}, fmt.Errorf("serialize package build: %w", err)
		}
		image, err := lockedPackageImage(ctx, s, lock)
		if err != nil {
			return sv1.PackageImage{}, err
		}
		ref := wv1.BuiltPackageRepo + image
		if _, err := tx.ExecContext(ctx, `INSERT INTO image_pins(reference,image_id) VALUES($1,$2) ON CONFLICT(reference) DO NOTHING`, ref, image); err != nil {
			return sv1.PackageImage{}, fmt.Errorf("record built image: %w", err)
		}
		return sv1.PackageImage{Image: ref}, nil
	})
}

func lockedPackageImage(ctx context.Context, s *Server, lock wv1.PackageLock) (string, error) {
	peer, err := restartPeer(s, ctx, "egress-gateway", s.deps.EgressURL)
	if err != nil {
		return "", err
	}
	client := ev1.Client{HTTP: peer}
	raw, err := client.FetchPackage(ctx, lock)
	if err != nil {
		return "", fmt.Errorf("fetch reviewed package: %w", err)
	}
	image, err := backend.BuildPackage(ctx, s.deps.Docker, lock, raw.BuildBytes(lock))
	if err != nil {
		return "", fmt.Errorf("build pinned package: %w", err)
	}
	return image, nil
}
