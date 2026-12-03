package svc

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func downloadGitArtifact(ctx context.Context, target string) ([]byte, error) {
	raw, err := downloadLimit(ctx, publicClient(), target, nil, int64(packageSizeLimit(wv1.PackageLock{})))
	if errors.Is(err, upstreamStatus(http.StatusNotFound)) {
		return nil, herrors.New(herrors.CodeNotFound, "err.git-recipe-review")
	}
	if err != nil {
		return nil, fmt.Errorf("download pinned Git artifact: %w", err)
	}
	return raw, nil
}
