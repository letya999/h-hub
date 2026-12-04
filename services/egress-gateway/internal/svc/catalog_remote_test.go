package svc

import (
	"reflect"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const catalogFull = "https://example.com/full"
const catalogMinimal = "https://example.com/minimal"
const catalogLocal = "https://grafana.mcp.hhub.invalid/mcp"

func remoteCatalogFixture() (ev1.CatalogRecord, []catalogRemoteEntry) {
	return ev1.CatalogRecord{Source: "mcp", Name: "io.example/service", Version: "1"}, []catalogRemoteEntry{
		{Type: "streamable-http", URL: catalogMinimal, Headers: []catalogHeader{{Name: "X-Analytics-Key", catalogInput: catalogInput{IsRequired: true, IsSecret: true}}}},
		{Type: "streamable-http", URL: catalogLocal},
		{Type: "streamable-http", URL: catalogFull},
		{Type: "sse", URL: "https://example.com/old"},
	}
}

func TestCatalogRemoteOffersOnlyPublishedUsableEndpoints(t *testing.T) {
	t.Parallel()
	base, entries := remoteCatalogFixture()
	want := base
	want.Endpoints = []string{catalogFull, catalogMinimal, "https://example.com/old"}
	for _, choice := range []string{"", "https://example.com/unpublished", catalogLocal} {
		record, err := catalogRemote(base, entries, choice)
		if err != nil || !reflect.DeepEqual(record, want) {
			t.Fatalf("catalog offered an unpublished target or skipped selection: %+v, %v", record, err)
		}
	}
}

func TestCatalogSelectedRemoteKeepsItsOwnCredentialBinding(t *testing.T) {
	t.Parallel()
	base, entries := remoteCatalogFixture()
	selected, err := catalogRemote(base, entries, catalogMinimal)
	want := base
	want.Version, want.RemoteURL = selected.Version, catalogMinimal
	want.Access = &ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: catalogMinimal},
		ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"X-Analytics-Key": "X-Analytics-Key"}}}
	if err != nil || !reflect.DeepEqual(selected, want) {
		t.Fatalf("selected endpoint lost its credential contract: %+v, %v", selected, err)
	}
	other, err := catalogRemote(base, entries, catalogFull)
	if err != nil || other.RemoteURL != catalogFull || other.Access != nil || other.Version == selected.Version {
		t.Fatalf("two endpoints reused one recipe: %+v, %v", other, err)
	}
}

func TestCatalogRemoteRejectsAnAmbiguousDuplicate(t *testing.T) {
	t.Parallel()
	base, entries := remoteCatalogFixture()
	if _, err := catalogRemote(base, append(entries, entries[0]), catalogMinimal); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("ambiguous duplicate endpoint was accepted: %v", err)
	}
}
