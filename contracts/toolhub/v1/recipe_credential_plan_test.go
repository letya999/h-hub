package v1

import (
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
)

func TestCredentialPlanSeparatesLaunchFromAccountCompatibility(t *testing.T) {
	t.Parallel()
	access := ev1.ConnectorAccess{RemoteEndpoint: "https://api.example/mcp", Headers: map[string]string{"Authorization": "token"}}
	remote := Recipe{Transport: "streamable-http", Packaging: RecipePackaging{Kind: "remote", Endpoint: access.RemoteEndpoint},
		Requirements: []RecipeRequirement{HTTPRequirement(&access, "")}}
	local := remote
	access.RemoteEndpoint, access.Origin = "", "https://api.example"
	local.Transport, local.Packaging = "stdio", RecipePackaging{Kind: "oci", Image: "image"}
	local.Requirements = []RecipeRequirement{HTTPRequirement(&access, "TOKEN")}
	a, b := CredentialPlan(remote, "connector-remote"), CredentialPlan(local, "connector-local")
	if !a.Valid() || !b.Valid() || a.Provider != b.Provider || a.Purpose != b.Purpose {
		t.Fatal("the same credential use was incompatible across transports")
	}
	if a.Digest == b.Digest || a.Destination == b.Destination || a.Operation == b.Operation {
		t.Fatal("different recipient permissions shared their binding plan")
	}
	access.Headers = map[string]string{"Authorization": "other_token"}
	local.Requirements = []RecipeRequirement{HTTPRequirement(&access, "TOKEN")}
	if got := CredentialPlan(local, "connector-local"); got.Purpose == b.Purpose {
		t.Fatal("a different credential schema reused the same account purpose")
	}
}
