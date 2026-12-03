package svc

import (
	"context"
	"net/http"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func (c Credentials) fetchPackage(ctx context.Context, lock wv1.PackageLock) (ev1.Package, error) {
	if err := lock.Validate(); err != nil {
		return ev1.Package{}, herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err)
	}
	client, limit, err := c.packageDownload(lock)
	if err != nil {
		return ev1.Package{}, err
	}
	raw, err := downloadLimit(ctx, client, lock.URL, nil, limit)
	if err != nil {
		return ev1.Package{}, herrors.Wrap(herrors.CodeUnavailable, "err.unavailable", err)
	}
	if !lock.Verify(raw) || len(raw) > packageSizeLimit(lock) {
		return ev1.Package{}, herrors.New(herrors.CodeConflict, "err.stale")
	}
	if lock.Git != nil || lock.MCPB != nil {
		return ev1.Package{Archive: raw}, nil
	}
	return ev1.Package{Wheel: raw}, nil
}

func (c Credentials) packageDownload(lock wv1.PackageLock) (*http.Client, int64, error) {
	if lock.MCPB == nil {
		return publicClient(), maxResponse, nil
	}
	client, err := c.remoteClient(lock.URL)
	return client, wv1.MaxBundleArchive, err
}

func packageSizeLimit(lock wv1.PackageLock) int {
	if lock.MCPB != nil {
		return wv1.MaxBundleArchive
	}
	return maxResponse / 2
}
