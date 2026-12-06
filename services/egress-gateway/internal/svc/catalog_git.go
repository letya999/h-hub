package svc

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/egress-gateway/internal/gitsource"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func (c CatalogRecipes) readGitCatalog(ctx context.Context, repo, revision string) (ev1.CatalogRecord, error) {
	record, err := gitsource.Read(ctx, repo, revision, downloadGitArtifact)
	var refusal *herrors.Error
	if !errors.As(err, &refusal) || refusal.Key != "err.git-launch" {
		return record, err //nolint:wrapcheck // preserve the exact source refusal
	}
	image, imageErr := resolvePublicImage(ctx, "ghcr.io/"+record.Name)
	if imageErr != nil || !matchesGitRevision(image, record) {
		return ev1.CatalogRecord{}, err //nolint:wrapcheck // keep the archive's review gap
	}
	return c.discoverResolvedOCI(ctx, image)
}

func matchesGitRevision(image inspectedImage, record ev1.CatalogRecord) bool {
	repo, _ := ev1.GitSourceLink(image.source)
	return repo == record.Name && wv1.ValidGitCommit(record.Version) && image.revision == record.Version
}

func downloadGitArtifact(ctx context.Context, target string) ([]byte, error) {
	limit := int64(maxResponse)
	if strings.HasPrefix(target, "https://codeload.github.com/") {
		limit = wv1.MaxGitArchive
	}
	raw, err := downloadLimit(ctx, publicClient("api.github.com"), target, nil, limit)
	var status upstreamStatus
	if errors.As(err, &status) && slices.Contains([]upstreamStatus{http.StatusNotFound, http.StatusGone, http.StatusConflict, http.StatusUnprocessableEntity}, status) {
		return nil, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if err != nil && herrors.CodeOf(err) != herrors.CodeInvalid {
		if status != 0 {
			e := herrors.Wrap(herrors.CodeUnavailable, "err.github-http", err)
			e.Args = map[string]any{"status": int(status)}
			return nil, e
		}
		return nil, herrors.Wrap(herrors.CodeUnavailable, "err.github-fetch", err)
	}
	return raw, err
}
