package svc

import (
	"cmp"
	"context"
	"encoding/json"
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
	return c.readGitReference(ctx, gitPublication{repo: repo, revision: revision, fetch: downloadGitArtifact, resolve: resolvePublicImage})
}

type gitPublication struct {
	repo, revision string
	fetch          func(context.Context, string) ([]byte, error)
	resolve        func(context.Context, string) (inspectedImage, error)
}

func (c CatalogRecipes) readGitReference(ctx context.Context, source gitPublication) (ev1.CatalogRecord, error) {
	if source.revision != "" && !wv1.ValidGitCommit(source.revision) {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("field", "revision") //nolint:wrapcheck // use the typed refusal
	}
	declared, err := source.declaredImages(ctx)
	if err != nil {
		return ev1.CatalogRecord{}, err
	}
	for _, candidates := range [][]string{declared, {"ghcr.io/" + source.repo}} {
		if record, found, err := c.tryGitImages(ctx, source, candidates); found || err != nil {
			return record, err
		}
	}
	if docker, err := c.dockerSourceRecord(ctx, "https://github.com/"+source.repo); err == nil {
		if record, found, err := c.tryGitImages(ctx, source, []string{docker.Image}); found || err != nil {
			return record, err
		}
	}
	if record, found, err := c.tryGitImages(ctx, source, []string{"docker.io/" + source.repo}); found || err != nil {
		return record, err
	}
	return gitsource.Read(ctx, source.repo, source.revision, source.fetch) //nolint:wrapcheck // preserve the source refusal
}

func (source gitPublication) declaredImages(ctx context.Context) ([]string, error) {
	address := "https://raw.githubusercontent.com/" + source.repo + "/" + cmp.Or(source.revision, "HEAD") + "/server.json"
	raw, err := readOptionalDeclaration(ctx, address, source.fetch)
	if err != nil || len(raw) == 0 {
		return nil, err
	}
	var manifest catalogServer
	if json.Unmarshal(raw, &manifest) != nil || len(manifest.Packages) > 12 {
		return nil, connectorNeedsReview("server.json")
	}
	var refs []string
	for _, pkg := range manifest.Packages {
		if ref, err := pkg.image(); pkg.stdioOCI() && err == nil {
			refs = append(refs, ref)
		}
	}
	return refs, nil
}

func (c CatalogRecipes) tryGitImages(ctx context.Context, source gitPublication, refs []string) (ev1.CatalogRecord, bool, error) {
	var matched inspectedImage
	for _, ref := range refs {
		image, err := source.resolve(ctx, ref)
		if err != nil || !source.matchesImage(image) {
			continue
		}
		if matched.Reference != "" && matched.Reference != image.Reference {
			err := herrors.New(herrors.CodeConflict, "err.connector-image-ambiguous")
			return ev1.CatalogRecord{}, false, err
		}
		matched = image
	}
	if matched.Reference == "" {
		return ev1.CatalogRecord{}, false, nil
	}
	record, err := c.verifiedImageSource(ctx, matched, source.fetch)
	return record, true, err
}

func (source gitPublication) matchesImage(image inspectedImage) bool {
	repo, branch := ev1.GitSourceLink(image.source)
	return branch == "" && repo == source.repo && wv1.ValidGitCommit(image.revision) &&
		(source.revision == "" || source.revision == image.revision)
}

func downloadGitArtifact(ctx context.Context, target string) ([]byte, error) {
	limit := int64(maxResponse)
	if strings.HasPrefix(target, "https://codeload.github.com/") {
		limit = wv1.MaxGitArchive
	}
	raw, err := downloadLimit(ctx, publicClient("api.github.com"), target, nil, limit)
	var status upstreamStatus
	if errors.As(err, &status) && slices.Contains([]upstreamStatus{http.StatusNotFound, http.StatusGone, http.StatusConflict, http.StatusUnprocessableEntity}, status) {
		if strings.HasPrefix(target, "https://api.github.com/") {
			return nil, herrors.New(herrors.CodeNotFound, "err.github-repository")
		}
		return nil, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if err != nil && herrors.CodeOf(err) == herrors.CodeUnavailable {
		if status != 0 {
			e := herrors.Wrap(herrors.CodeUnavailable, "err.github-http", err)
			e.Args = map[string]any{"status": int(status)}
			return nil, e
		}
		return nil, herrors.Wrap(herrors.CodeUnavailable, "err.unavailable", err)
	}
	return raw, err
}
