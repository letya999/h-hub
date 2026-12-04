package v1

import (
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
)

func TestCredentialRecipeRequiresReviewedProbe(t *testing.T) {
	t.Parallel()
	access := &ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: "https://peer.example/mcp"},
		ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "api_key"}}}
	r := Recipe{Requirements: []RecipeRequirement{HTTPRequirement(access, "")}}
	if HasReviewedVerification(r) {
		t.Fatal("the presence of a bearer token opened an unreviewed form")
	}
	access.Verification = &ev1.ConnectorVerification{Path: "/account", AccountKey: "account", PermissionKey: "permission", Permission: "tools.read"}
	if !access.Valid() || !HasReviewedVerification(r) {
		t.Fatal("the reviewed operation was not available to intake")
	}
}
