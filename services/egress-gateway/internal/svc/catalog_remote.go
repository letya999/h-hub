package svc

import (
	"maps"
	"slices"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func catalogRemote(out ev1.CatalogRecord, entries []catalogRemoteEntry, chosen string) (ev1.CatalogRecord, error) {
	options := make(map[string]ev1.CatalogRecord)
	for _, entry := range entries {
		option, err := publishedRemote(entry)
		if err != nil {
			if len(entries) == 1 {
				return out, err
			}
			continue
		}
		if _, duplicate := options[option.RemoteURL]; duplicate {
			return ev1.CatalogRecord{}, connectorNeedsReview("remote endpoint")
		}
		options[option.RemoteURL] = option
	}
	if len(options) == 0 {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.connector-missing-hosts")
	}
	endpoints := slices.Sorted(maps.Keys(options))
	if chosen == "" && len(endpoints) == 1 {
		chosen = endpoints[0]
	}
	option, ok := options[chosen]
	if !ok {
		out.Endpoints = endpoints
		return out, nil
	}
	out.RemoteURL, out.Access, out.SSE = chosen, option.Access, option.SSE
	if len(entries) > 1 {
		out.Version += "-remote-" + strings.TrimPrefix(digestOf([]byte(chosen)), "sha256:")
	}
	return out, nil
}

func publishedRemote(entry catalogRemoteEntry) (ev1.CatalogRecord, error) {
	var out ev1.CatalogRecord
	if !slices.Contains([]string{"streamable-http", "sse"}, entry.Type) {
		return out, connectorUnsupportedProtocol(entry.Type)
	}
	u, err := parseRemoteURL(entry.URL)
	if err != nil {
		return out, err
	}
	endpoint := u.String()
	if localMCPAddress(endpoint) {
		return out, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	out.RemoteURL = endpoint
	if entry.Type == "sse" {
		out.SSE = &ev1.SSEMessages{Path: u.Path, Query: "sessionid"}
		if !out.SSE.Valid(endpoint) {
			return out, connectorUnsupportedProtocol("sse")
		}
	}
	out.Access, err = remoteCatalogAccess(endpoint, entry.Headers)
	return out, err
}
