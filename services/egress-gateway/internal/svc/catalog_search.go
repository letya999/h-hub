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

func (c CatalogRecipes) searchCatalog(ctx context.Context, req ev1.CatalogReq) (ev1.CatalogRecord, error) {
	query, search := strings.ToLower(strings.TrimSpace(req.Query)), catalogSearches[req.Source]
	if search == nil || req.URL+req.Endpoint+req.Auth != "" || !ev1.ValidCatalogQuery(query) {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return ev1.CatalogRecord{Matches: search(c, ctx, query)}, nil
}

func (c CatalogRecipes) searchMCP(ctx context.Context, query string) []ev1.CatalogRecord {
	values := url.Values{"search": {query}, "version": {"latest"}, "limit": {"10"}}
	raw, err := readConfiguredCatalog(ctx, c.Sources, "mcp", registryServers+"?"+values.Encode(), maxResponse)
	var page registryVersionPage
	if err != nil || json.Unmarshal(raw, &page) != nil {
		return nil
	}
	var out []ev1.CatalogRecord
	for _, entry := range page.Servers {
		s := entry.Server
		if entry.Meta.Official.Status == "active" && validCatalogIdentity(s) {
			out = append(out, ev1.CatalogRecord{Source: "mcp", Name: s.Name, Version: s.Version, Publisher: strings.SplitN(s.Name, "/", 2)[0], Provenance: registryVersionURL(s.Name, s.Version)})
		}
	}
	return out[:min(len(out), 10)]
}

func (c CatalogRecipes) searchToolHive(ctx context.Context, query string) []ev1.CatalogRecord {
	servers, err := c.toolhiveServers(ctx)
	if err != nil {
		return nil
	}
	var out []ev1.CatalogRecord
	for _, s := range servers {
		publisher, slug, _ := strings.Cut(s.Name, "/")
		if strings.Contains(strings.ToLower(s.Name), query) && toolhiveEntry.MatchString(slug) && recordVersion.MatchString(s.Version) {
			out = append(out, ev1.CatalogRecord{Source: "toolhive", Name: s.Name, Version: s.Version, Publisher: publisher, Provenance: toolhiveRaw + slug + "/server.json"})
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
		if strings.Contains(name, query) && toolhiveEntry.MatchString(name) {
			out = append(out, ev1.CatalogRecord{Source: "docker", Name: name, Version: "1", Provenance: dockerCatalogRoot + name + "/overview"})
		}
	}
	return out[:min(len(out), 10)]
}
