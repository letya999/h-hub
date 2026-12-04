package registry

import (
	"encoding/json"
	"strings"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestRegistryRefusesSecretRuntimeDefaults(t *testing.T) {
	t.Parallel()
	server := registryFixture(t)
	recipe, err := Draft("toolhive", server, nil)
	if herrors.CodeOf(err) != herrors.CodeInvalid || strings.Contains(err.Error(), "fixture-private-default") || len(recipe.Launch.Argv) != 0 {
		t.Fatal("a secret runtime argument reached launch data or the failure message")
	}
}

func TestRecipeDigestBindsTheReviewedRequirement(t *testing.T) {
	t.Parallel()
	const endpoint = "https://example.com/mcp"
	recipe, err := thv1.DraftCatalogRecipe(ev1.CatalogRecord{Source: "remote", Name: "fixture", Version: "1", RemoteURL: endpoint,
		Access: &ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: endpoint},
			ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"Api-Key": "api_key"}}}}, ev1.Image{})
	if err != nil {
		t.Fatal(err)
	}
	recipe.Digest = recipe.ContentDigest()
	raw, err := json.Marshal(recipe)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := thv1.DecodeRecipe(raw)
	if err != nil || replayed.ContentDigest() != recipe.Digest {
		t.Fatalf("digest changed on replay: %v", err)
	}
	replayed.Requirements[0].Recipient.Destination = "https://other.example.com/mcp"
	if replayed.ContentDigest() == recipe.Digest || replayed.Compatible() {
		t.Fatal("a different recipient retained the approved digest or became launchable")
	}
}

func TestRegistryOmitsSecretEnvironmentDefaults(t *testing.T) {
	t.Parallel()
	server := registryFixture(t)
	server.Packages[0].RuntimeArgs = nil
	recipe, err := Draft("toolhive", server, nil)
	if err != nil || len(recipe.Requirements) != 1 || len(recipe.Requirements[0].Fields) != 1 ||
		recipe.Requirements[0].Fields[0].ID != "FIXTURE_KEY" || recipe.Compatible() {
		t.Fatalf("an environment field without reviewed delivery became launchable: %v", err)
	}
}

func registryFixture(t *testing.T) Server {
	t.Helper()
	const raw = `{"servers":[{"name":"example/fixture","version":"1","packages":[{
		"registryType":"oci","identifier":"example.com/fixture@sha256:` + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" + `",
		"runtimeHint":"/fixture","transport":{"type":"stdio"},
		"runtimeArguments":[{"isSecret":true,"default":"fixture-private-default"}],
		"environmentVariables":[{"name":"FIXTURE_KEY","isSecret":true,"default":"fixture-env-default"}]}]}]}`
	servers, err := Decode([]byte(raw))
	if err != nil || len(servers) != 1 {
		t.Fatalf("registry fixture: %v", err)
	}
	return servers[0]
}
