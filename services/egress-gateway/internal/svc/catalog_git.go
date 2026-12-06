package svc

import (
	"context"
	"errors"
	"net/http"
	"slices"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func downloadGitArtifact(ctx context.Context, target string) ([]byte, error) {
	raw, err := downloadLimit(ctx, publicClient("api.github.com"), target, nil, int64(packageSizeLimit(wv1.PackageLock{})))
	var status upstreamStatus
	if errors.As(err, &status) && slices.Contains([]upstreamStatus{http.StatusNotFound, http.StatusGone, http.StatusConflict, http.StatusUnprocessableEntity}, status) {
		return nil, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	return raw, err
}
