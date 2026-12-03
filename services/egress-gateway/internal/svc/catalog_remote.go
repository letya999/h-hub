package svc

import (
	"cmp"
	"fmt"
	"maps"
	"net/url"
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
			return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
		}
		options[option.RemoteURL] = option
	}
	if len(options) == 0 {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	endpoints := slices.Sorted(maps.Keys(options))
	if len(endpoints) == 1 {
		chosen = cmp.Or(chosen, endpoints[0])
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
	if entry.Type != "streamable-http" && entry.Type != "sse" {
		return out, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	endpoint, err := remoteURL(entry.URL)
	if err != nil {
		return out, err
	}
	if localMCPAddress(endpoint) {
		return out, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	out.RemoteURL = endpoint
	if entry.Type == "sse" {
		u, err := url.Parse(endpoint)
		if err != nil {
			return out, fmt.Errorf("parse published SSE endpoint: %w", err)
		}
		out.SSE = &ev1.SSEMessages{Path: u.Path, Query: "sessionid"}
		if !out.SSE.Valid(endpoint) {
			return out, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
		}
	}
	out.Access, err = remoteCatalogAccess(endpoint, entry.Headers)
	return out, err
}
