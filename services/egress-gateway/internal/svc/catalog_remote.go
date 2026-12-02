package svc

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func catalogRemote(out ev1.CatalogRecord, entries []catalogRemoteEntry, chosen string) (ev1.CatalogRecord, error) {
	options := make(map[string]*ev1.ConnectorAccess)
	for _, entry := range entries {
		endpoint, access, err := publishedRemote(entry)
		if err != nil {
			if len(entries) == 1 {
				return out, err
			}
			continue
		}
		if _, duplicate := options[endpoint]; duplicate {
			return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
		}
		options[endpoint] = access
	}
	if len(options) == 0 {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	endpoints := slices.Sorted(maps.Keys(options))
	if len(endpoints) == 1 {
		chosen = cmp.Or(chosen, endpoints[0])
	}
	access, ok := options[chosen]
	if !ok {
		out.Endpoints = endpoints
		return out, nil
	}
	out.RemoteURL, out.Access = chosen, access
	if len(entries) > 1 {
		out.Version += "-remote-" + strings.TrimPrefix(digestOf([]byte(chosen)), "sha256:")
	}
	return out, nil
}

func publishedRemote(entry catalogRemoteEntry) (string, *ev1.ConnectorAccess, error) {
	if entry.Type != "streamable-http" {
		return "", nil, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	endpoint, err := remoteURL(entry.URL)
	if err != nil {
		return "", nil, err
	}
	if localMCPAddress(endpoint) {
		return "", nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	access, err := remoteCatalogAccess(endpoint, entry.Headers)
	return endpoint, access, err
}
