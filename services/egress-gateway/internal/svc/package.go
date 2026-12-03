package svc

import (
	"context"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func fetchPackage(ctx context.Context, lock wv1.PackageLock) (ev1.Package, error) {
	if err := lock.Validate(); err != nil {
		return ev1.Package{}, herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err)
	}
	raw, err := download(ctx, publicClient(), lock.URL, nil)
	if err != nil {
		return ev1.Package{}, herrors.Wrap(herrors.CodeUnavailable, "err.unavailable", err)
	}
	if len(raw) > maxResponse/2 || !lock.Verify(raw) {
		return ev1.Package{}, herrors.New(herrors.CodeConflict, "err.stale")
	}
	if lock.Git != nil {
		return ev1.Package{Archive: raw}, nil
	}
	return ev1.Package{Wheel: raw}, nil
}
