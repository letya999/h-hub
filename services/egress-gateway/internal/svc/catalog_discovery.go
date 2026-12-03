package svc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"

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

func (c CatalogRecipes) discoverCatalogOCI(ctx context.Context, ref string) (ev1.CatalogRecord, error) {
	image, err := resolvePublicImage(ctx, ref)
	if err != nil {
		return ev1.CatalogRecord{}, herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err)
	}
	record, err := c.discoverPublishedOCI(ctx, image, c.readRegistryVersions, resolveImage)
	var reason *herrors.Error
	if errors.As(err, &reason) && reason.Key == "err.connector-source" {
		record, err = c.discoverDockerOCI(ctx, image)
		if herrors.CodeOf(err) == herrors.CodeNotFound {
			return c.discoverToolHiveOCI(ctx, image)
		}
	}
	return record, err
}

func (c CatalogRecipes) discoverPublishedOCI(ctx context.Context, image inspectedImage,
	versions func(context.Context, string, string) (registryVersionPage, error),
	resolve func(context.Context, ev1.ImageReq) (ev1.Image, error)) (ev1.CatalogRecord, error) {
	var out ev1.CatalogRecord
	if len(image.catalog) > 180 || !recordName.MatchString(image.catalog) {
		return out, herrors.New(herrors.CodeInvalid, "err.connector-source")
	}
	candidates, err := registryImageCandidates(ctx, image, versions)
	if err != nil {
		return out, err
	}
	candidate, err := selectRegistryImage(ctx, image, candidates, resolve)
	if err != nil {
		return out, err
	}
	entry := candidate.entry.Server
	return c.catalogOCIRecord("mcp", registryVersionURL(entry.Name, entry.Version), image, candidate)
}

func (c CatalogRecipes) catalogOCIRecord(source, endpoint string, image inspectedImage, candidate registryImageCandidate) (ev1.CatalogRecord, error) {
	var out ev1.CatalogRecord
	server := candidate.entry.Server
	server.Packages = []catalogPackage{candidate.pkg}
	record, err := c.catalogRecord(source, endpoint, server, "")
	if err != nil {
		return out, herrors.Wrap(herrors.CodeInvalid, "err.connector-launch-config", err)
	}
	if record.Image != candidate.ref && record.Image != image.Reference {
		return out, herrors.New(herrors.CodeConflict, "err.stale")
	}
	record.Image = image.Reference
	return record, requireReviewedPin(record)
}

func (c CatalogRecipes) readRegistryVersions(ctx context.Context, name, cursor string) (registryVersionPage, error) {
	var page registryVersionPage
	query := url.Values{"limit": {"20"}}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	endpoint := registryServers + url.PathEscape(name) + "/versions?" + query.Encode()
	raw, err := readConfiguredCatalog(ctx, c.Sources, "mcp", endpoint, maxResponse)
	if errors.Is(err, upstreamStatus(http.StatusNotFound)) {
		return page, nil
	}
	if err != nil {
		return page, herrors.Wrap(herrors.CodeUnavailable, "err.unavailable", err)
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return page, herrors.Wrap(herrors.CodeUnavailable, "err.unavailable", fmt.Errorf("decode MCP version history: %w", err))
	}
	return page, nil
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
	if entry.Meta.Official.Status != "active" || entry.Server.Name != wanted.catalog || !recordVersion.MatchString(entry.Server.Version) {
		return out
	}
	return appendPublishedImages(out, wanted, entry)
}

func appendPublishedImages(out []registryImageCandidate, wanted inspectedImage, entry registryVersion) []registryImageCandidate {
	for _, pkg := range entry.Server.Packages {
		ref, err := pkg.image()
		if pkg.RegistryType != "oci" || pkg.Transport.Type != "stdio" || err != nil {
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
	matches := exactRegistryImages(wanted, candidates)
	if len(matches) == 0 {
		var err error
		matches, err = matchingRegistryPins(ctx, wanted, candidates, resolve)
		if err != nil {
			return registryImageCandidate{}, err
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	latest := slices.DeleteFunc(matches, func(c registryImageCandidate) bool { return !c.entry.Meta.Official.IsLatest })
	if len(latest) == 1 {
		return latest[0], nil
	}
	return registryImageCandidate{}, herrors.New(herrors.CodeInvalid, "err.connector-source")
}

func exactRegistryImages(wanted inspectedImage, candidates []registryImageCandidate) []registryImageCandidate {
	var out []registryImageCandidate
	for _, candidate := range candidates {
		if candidate.image.selector == wanted.requested.selector || candidate.ref == wanted.Reference {
			out = append(out, candidate)
		}
	}
	return out
}

func matchingRegistryPins(ctx context.Context, wanted inspectedImage, candidates []registryImageCandidate,
	resolve func(context.Context, ev1.ImageReq) (ev1.Image, error)) ([]registryImageCandidate, error) {
	// shortcut: bound tag comparisons for historical images, use the exact catalog version for larger histories.
	if len(candidates) > 5 {
		candidates = slices.DeleteFunc(candidates, func(c registryImageCandidate) bool { return !c.entry.Meta.Official.IsLatest })
	}
	var out []registryImageCandidate
	for _, candidate := range candidates {
		pin, err := resolve(ctx, ev1.ImageReq{Reference: candidate.ref})
		if err != nil {
			return nil, err
		}
		if pin.Reference == wanted.Reference {
			out = append(out, candidate)
		}
	}
	return out, nil
}
