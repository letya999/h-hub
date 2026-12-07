package svc

import (
	"strings"
	"testing"

	regwire "github.com/letya999/h-hub/contracts/toolhub/registry"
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
