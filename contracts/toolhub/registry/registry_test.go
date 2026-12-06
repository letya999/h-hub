package registry

import (
	"encoding/json"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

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
	replayed.Access().RemoteEndpoint = "https://other.example.com/mcp"
	if replayed.ContentDigest() == recipe.Digest || replayed.Compatible() {
		t.Fatal("a different recipient retained the approved digest or became launchable")
	}
}
