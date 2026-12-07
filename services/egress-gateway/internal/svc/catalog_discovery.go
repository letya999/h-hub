package svc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const registryServers = "https://registry.modelcontextprotocol.io/v0.1/servers/"

func registryVersionURL(name, version string) string {
	return registryServers + url.PathEscape(name) + "/versions/" + url.PathEscape(version)
}

type registryVersionPage struct {
	Servers  []registryVersion
	Metadata struct{ NextCursor string }
}

type registryImageCandidate struct {
	entry registryVersion
	pkg   catalogPackage
	ref   string
	image registryImage
}

func (c CatalogRecipes) discoverResolvedOCI(ctx context.Context, image inspectedImage) (ev1.CatalogRecord, error) {
	exactRegistryEntry := func(ctx context.Context, image inspectedImage) (ev1.CatalogRecord, error) {
		return discoverPublishedOCI(ctx, image, c.readRegistryVersions, resolveImage)
	}
	for _, discover := range []func(context.Context, inspectedImage) (ev1.CatalogRecord, error){exactRegistryEntry, c.searchRegistryImage, c.discoverDockerOCI, c.discoverToolHiveOCI} {
		record, err := discover(ctx, image)
		var reason *herrors.Error
		if !errors.As(err, &reason) || reason.Key != "err.connector-source" {
			return record, err
		}
	}
	return c.verifiedImageSource(ctx, image, downloadGitArtifact)
}

func (c CatalogRecipes) discoverToolHiveOCI(ctx context.Context, image inspectedImage) (ev1.CatalogRecord, error) {
	parts := strings.Split(image.requested.name, "/")
	name := strings.TrimPrefix(strings.TrimPrefix(parts[len(parts)-1], "mcp-server-"), "mcp-")
	for _, match := range c.searchToolHive(ctx, name) {
		record, err := c.readPublishedCatalog(ctx, ev1.CatalogReq{URL: match.Provenance})
		if err != nil {
			continue
		}
		ref, err := imageReference(record.Image)
		if err != nil || !ref.sameRepository(image.requested) {
			continue
		}
		if pinned, err := matchCatalogPin(ctx, record, image.Reference, resolveImage); err == nil {
			return pinned, nil
		}
	}
	return ev1.CatalogRecord{}, herrors.New(herrors.CodeNotFound, "err.connector-source")
}

func discoverPublishedOCI(ctx context.Context, image inspectedImage,
	versions func(context.Context, string, string) (registryVersionPage, error),
	resolve func(context.Context, ev1.ImageReq) (ev1.Image, error)) (ev1.CatalogRecord, error) {
	if image.catalog == "" {
		image.catalog = githubRegistryIdentity(image)
	}
	if len(image.catalog) > 180 || !recordName.MatchString(image.catalog) {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.connector-source")
	}
	candidates, err := registryImageCandidates(ctx, image, versions)
	if err != nil {
		return ev1.CatalogRecord{}, err
	}
	candidate, err := selectRegistryImage(ctx, image, candidates, resolve)
	if err != nil {
		return ev1.CatalogRecord{}, err
	}
	return recordForRegistryImage(image, candidate)
}

func (c CatalogRecipes) searchRegistryImage(ctx context.Context, image inspectedImage) (ev1.CatalogRecord, error) {
	name := image.requested.name[strings.LastIndexByte(image.requested.name, '/')+1:]
	query := url.Values{"search": {name}, "version": {"latest"}, "limit": {"15"}}
	page, err := c.readRegistryPage(ctx, registryServers+"?"+query.Encode())
	if err != nil {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeNotFound, "err.connector-source")
	}
	image.catalog = ""
	var candidates []registryImageCandidate
	for _, entry := range page.Servers {
		candidates = appendRegistryImages(candidates, image, entry)
	}
	candidate, err := selectRegistryImage(ctx, image, candidates, resolveImage)
	if err != nil {
		return ev1.CatalogRecord{}, err
	}
	return recordForRegistryImage(image, candidate)
}

func recordForRegistryImage(image inspectedImage, candidate registryImageCandidate) (ev1.CatalogRecord, error) {
	server := candidate.entry.Server
	server.Packages = []catalogPackage{candidate.pkg}
	record, err := catalogRecord("mcp", registryVersionURL(server.Name, server.Version), server, "")
	if err != nil {
		return ev1.CatalogRecord{}, err
	}
	if record.Image != candidate.ref && record.Image != image.Reference {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeConflict, "err.connector-pin-mismatch")
	}
	record.Image = image.Reference
	return record, nil
}

func githubRegistryIdentity(image inspectedImage) string {
	owner, name, _ := strings.Cut(image.requested.name, "/")
	if image.requested.host != "ghcr.io" {
		return ""
	}
	repo, _ := ev1.GitSourceLink(image.source)
	if strings.HasPrefix(repo, owner+"/") {
		return "io.github." + repo
	}
	if strings.Contains(name, "/") {
		return ""
	}
	return "io.github." + image.requested.name
}

func (c CatalogRecipes) readRegistryVersions(ctx context.Context, name, cursor string) (registryVersionPage, error) {
	query := url.Values{"limit": {"20"}}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	page, err := c.readRegistryPage(ctx, registryServers+url.PathEscape(name)+"/versions?"+query.Encode())
	if errors.Is(err, upstreamStatus(http.StatusNotFound)) {
		return page, nil
	}
	if err != nil {
		return page, herrors.Wrap(herrors.CodeUnavailable, "err.unavailable", err)
	}
	return page, nil
}

func (c CatalogRecipes) readRegistryPage(ctx context.Context, endpoint string) (registryVersionPage, error) {
	var page registryVersionPage
	raw, err := readConfiguredCatalog(ctx, c.Sources, "mcp", endpoint, maxResponse)
	if err != nil {
		return page, err
	}
	err = json.Unmarshal(raw, &page)
	return page, err //nolint:wrapcheck // caller controls the catalog error policy
}

func registryImageCandidates(ctx context.Context, image inspectedImage,
	versions func(context.Context, string, string) (registryVersionPage, error)) ([]registryImageCandidate, error) {
	var candidates []registryImageCandidate
	var cursor string
	for range 4 {
		page, err := versions(ctx, image.catalog, cursor)
		if err != nil {
			return nil, err
		}
		for _, entry := range page.Servers {
			candidates = appendRegistryImages(candidates, image, entry)
		}
		next := page.Metadata.NextCursor
		if next == "" {
			return candidates, nil
		}
		if next == cursor || len(next) > 512 {
			break
		}
		cursor = next
	}
	return nil, herrors.New(herrors.CodeInvalid, "err.connector-source")
}

func appendRegistryImages(out []registryImageCandidate, wanted inspectedImage, entry registryVersion) []registryImageCandidate {
	if entry.Meta.Official.Status != "active" || wanted.catalog != "" && entry.Server.Name != wanted.catalog ||
		!validCatalogIdentity(entry.Server) {
		return out
	}
	for _, pkg := range entry.Server.Packages {
		ref, err := pkg.image()
		if !pkg.stdioOCI() || err != nil {
			continue
		}
		image, err := imageReference(ref)
		if err == nil && image.sameRepository(wanted.requested) {
			out = append(out, registryImageCandidate{entry: entry, pkg: pkg, ref: ref, image: image})
		}
	}
	return out
}

func selectRegistryImage(ctx context.Context, wanted inspectedImage, candidates []registryImageCandidate,
	resolve func(context.Context, ev1.ImageReq) (ev1.Image, error)) (registryImageCandidate, error) {
	matches := slices.DeleteFunc(slices.Clone(candidates), func(c registryImageCandidate) bool {
		return c.image.selector != wanted.requested.selector && c.ref != wanted.Reference
	})
	if len(matches) == 0 {
		var err error
		matches, err = matchRegistryDigests(ctx, wanted.Reference, candidates, resolve)
		if err != nil {
			return registryImageCandidate{}, err
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		if current := latestRegistryImages(matches); len(current) == 1 {
			return current[0], nil
		}
		return registryImageCandidate{}, herrors.New(herrors.CodeConflict, "err.connector-image-ambiguous")
	}
	return registryImageCandidate{}, herrors.New(herrors.CodeInvalid, "err.connector-source")
}

func matchRegistryDigests(ctx context.Context, wanted string, candidates []registryImageCandidate,
	resolve func(context.Context, ev1.ImageReq) (ev1.Image, error)) ([]registryImageCandidate, error) {
	if len(candidates) > 5 {
		candidates = latestRegistryImages(candidates)
	}
	var matches []registryImageCandidate
	for _, candidate := range candidates {
		pin, err := resolve(ctx, ev1.ImageReq{Reference: candidate.ref})
		if err != nil {
			return nil, err
		}
		if pin.Reference == wanted {
			matches = append(matches, candidate)
		}
	}
	return matches, nil
}

func latestRegistryImages(items []registryImageCandidate) []registryImageCandidate {
	return slices.DeleteFunc(items, func(c registryImageCandidate) bool { return !c.entry.Meta.Official.IsLatest })
}
