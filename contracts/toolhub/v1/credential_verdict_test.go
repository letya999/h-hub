package v1

import (
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
)

func TestCredentialRecipeDoesNotRequireAPublishedProbe(t *testing.T) {
	t.Parallel()
	access := &ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: "https://peer.example/mcp"},
		ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "api_key"}}}
	r := Recipe{Packaging: RecipePackaging{Kind: "remote", Endpoint: "https://peer.example/mcp"},
		Requirements: []RecipeRequirement{HTTPRequirement(access, "")}}
	binding := cv1.ConnectorBinding{Request: "request-remote-auth", Owner: "owner", Space: "space", Recipe: r.Ref(), Scope: access.Scope(), Fields: access.Fields()}
	if got := r.RemoteAuthorization(binding, true); got == nil || !got.Verify || got.Access == nil {
		t.Fatalf("the credential form waited for a provider-specific proof: %+v", got)
	}
}
