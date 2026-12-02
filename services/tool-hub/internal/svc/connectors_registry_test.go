package svc

import (
	regwire "github.com/letya999/h-hub/contracts/toolhub/registry"
	"reflect"
	"slices"
	"strings"
	"testing"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

func TestConnectorProjectionKeepsDistinctToolNames(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", 59)
	names := []string{
		thv1.ConnectorToolName(long, "get_current_time"),
		thv1.ConnectorToolName(long, "convert_time"),
		thv1.ConnectorToolName(long+"b", "get_current_time"),
		thv1.ConnectorToolName("clock", "get/time"),
		thv1.ConnectorToolName("clock", "get_time"),
	}
	seen := map[string]bool{}
	for _, name := range names {
		if !thv1.ValidToolName(name) || seen[name] {
			t.Fatalf("invalid or duplicate connector tool name %q", name)
		}
		seen[name] = true
	}
	if got := thv1.ConnectorToolName("clock", "get_current_time"); got != "conn_clock_get_current_time" {
		t.Fatalf("short connector tool name changed to %q", got)
	}
}

func TestConnectorSearchMatchesFullRecipeReference(t *testing.T) {
	t.Parallel()
	recipe := thv1.Recipe{Registry: "operator", Name: "reference-time", Version: "2026.7.10"}
	if !regwire.Matches(recipe, "operator:reference-time@2026.7.10") {
		t.Fatal("an exact recipe reference must find its catalog entry")
	}
	if regwire.Matches(recipe, "operator:reference-time@2026.7.1") {
		t.Fatal("a different version must not find this catalog entry")
	}
}

func TestRegistryDraftsAreDeterministic(t *testing.T) {
	t.Parallel()
	cases := []struct{ source, name, version string }{
		{"mcp", "io.github.modelcontextprotocol/server-time", "2026.11.27"},
		{"mcp", "ai.aliengiraffe/spotdb", "0.1.0"},
		{"toolhive", "io.github.stacklok/time", "1.0.0"},
		{"toolhive", "io.github.stacklok/github", "1.0.0"},
	}
	for _, tc := range cases {
		assertDeterministicDraft(t, tc.source, tc.name, tc.version)
	}
	assertRegistryMetadata(t)
}

func assertDeterministicDraft(t *testing.T, source, name, version string) {
	t.Helper()
	record := mustRecord(t, source, name, version)
	a, err := draftRecipe(source, record)
	if err != nil {
		t.Fatalf("draft %s: %v", name, err)
	}
	b, err := draftRecipe(source, record)
	if err != nil {
		t.Fatalf("redraft %s: %v", name, err)
	}
	if a.Digest == "" || !reflect.DeepEqual(a, b) {
		t.Fatalf("nondeterministic recipe %+v vs %+v", a, b)
	}
	if len(a.Inventory.Tools) == 0 || a.Packaging.Image == "" || len(a.Launch.Argv) == 0 {
		t.Fatalf("incomplete recipe %+v", a)
	}
}

func assertRegistryMetadata(t *testing.T) {
	t.Helper()
	github, err := draftRecipe("toolhive", mustRecord(t, "toolhive", "io.github.stacklok/github", "1.0.0"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(github.CredentialFieldIDs(), "GITHUB_PERSONAL_ACCESS_TOKEN") || !slices.Contains(github.Launch.Hosts, ".github.com") {
		t.Fatalf("github metadata lost: %+v", github)
	}
	spot, err := draftRecipe("mcp", mustRecord(t, "mcp", "ai.aliengiraffe/spotdb", "0.1.0"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(spot.CredentialFieldIDs(), "X-API-Key") {
		t.Fatalf("secret field lost: %+v", spot)
	}
}

func mustRecord(t *testing.T, source, name, version string) regwire.Server {
	t.Helper()
	record, err := registryRecord(source, name, version)
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func draftRecipe(source string, server regwire.Server) (thv1.Recipe, error) {
	return regwire.DraftBundled(platformFS, source, server) //nolint:wrapcheck // preserve registry refusal
}

func registryRecord(source, name, version string) (regwire.Server, error) {
	return regwire.FindBundled(platformFS, source, name, version) //nolint:wrapcheck // preserve registry refusal
}

func operatorCatalog() ([]thv1.Recipe, error) {
	return regwire.ReadOperatorCatalog(platformFS) //nolint:wrapcheck // preserve catalog parse error
}
