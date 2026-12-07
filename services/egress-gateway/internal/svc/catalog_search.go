package svc

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

var catalogSearches = map[string]func(CatalogRecipes, context.Context, string) []ev1.CatalogRecord{
	"mcp": CatalogRecipes.searchMCP, "toolhive": CatalogRecipes.searchToolHive, "docker": CatalogRecipes.searchDocker,
}

const toolhiveIndex = toolhiveRawBranch + "pkg/catalog/toolhive/data/registry-upstream.json"

func (c CatalogRecipes) searchCatalog(ctx context.Context, req ev1.CatalogReq) (ev1.CatalogRecord, error) {
	query, search := strings.TrimSpace(req.Query), catalogSearches[req.Source]
	if search == nil || req.URL+req.Endpoint+req.Auth != "" || !ev1.ValidCatalogQuery(query) {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return ev1.CatalogRecord{Matches: search(c, ctx, strings.ToLower(query))}, nil
}

func (c CatalogRecipes) searchMCP(ctx context.Context, query string) []ev1.CatalogRecord {
	values := url.Values{"search": {query}, "version": {"latest"}, "limit": {"10"}}
	page, err := c.readRegistryPage(ctx, registryServers+"?"+values.Encode())
	if err != nil {
		return nil
	}
	var out []ev1.CatalogRecord
	for _, entry := range page.Servers {
		s := entry.Server
		if entry.Meta.Official.Status == "active" && validCatalogIdentity(s) {
			out = append(out, ev1.CatalogRecord{Source: "mcp", Name: s.Name, Version: s.Version,
				Publisher: strings.SplitN(s.Name, "/", 2)[0], Provenance: registryVersionURL(s.Name, s.Version), Repository: catalogRepository(s.Repository.URL)})
		}
	}
	return out[:min(len(out), 10)]
}

func (c CatalogRecipes) searchToolHive(ctx context.Context, query string) []ev1.CatalogRecord {
	raw, err := readConfiguredCatalog(ctx, c.Sources, "toolhive", toolhiveIndex, catalogIndexLimit)
	var index struct {
		Data struct{ Servers []catalogServer }
	}
	if err != nil || json.Unmarshal(raw, &index) != nil {
		return nil
	}
	var out []ev1.CatalogRecord
	for _, s := range index.Data.Servers {
		publisher, slug, _ := strings.Cut(s.Name, "/")
		if strings.Contains(strings.ToLower(s.Name), query) && toolhiveEntry.MatchString(slug) && recordVersion.MatchString(s.Version) {
			out = append(out, ev1.CatalogRecord{Source: "toolhive", Name: s.Name, Version: s.Version,
				Publisher: publisher, Provenance: toolhiveRaw + slug + "/server.json", Repository: catalogRepository(s.Repository.URL)})
		}
	}
	return out[:min(len(out), 10)]
}

func (c CatalogRecipes) searchDocker(ctx context.Context, query string) []ev1.CatalogRecord {
	raw, err := loadDockerCatalog(ctx, c.Sources.DockerArtifact)
	var index dockerCatalogIndex
	if err != nil || json.Unmarshal(raw, &index) != nil {
		return nil
	}
	var out []ev1.CatalogRecord
	for _, entry := range index.Servers {
		name := entry.Snapshot.Server.Name
		if !toolhiveEntry.MatchString(name) {
			continue
		}
		repository := catalogRepository(knownDockerSource(entry))
		page := dockerCatalogRoot + name + "/overview"
		_, stem, _ := strings.Cut(query, "/")
		if repository == nil && (query == name || strings.TrimSuffix(strings.TrimPrefix(stem, "mcp-"), "-mcp") == name) {
			repository = dockerOverviewRepository(ctx, page)
		}
		if strings.Contains(name, query) || repository != nil && strings.Contains(repository.URL, query) {
			out = append(out, ev1.CatalogRecord{Source: "docker", Name: name, Version: "1",
				Provenance: page, Repository: repository})
		}
	}
	return out[:min(len(out), 10)]
}
