package v1

import (
	"reflect"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestCredentialPlanSeparatesLaunchFromAccountCompatibility(t *testing.T) {
	t.Parallel()
	access := ev1.ConnectorAccess{Destination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: "https://api.example/mcp"},
		Application: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "token"}}}
	remote := Recipe{Launch: RecipeLaunch{Transport: "streamable-http"}, Source: RecipeSource{Kind: "remote", Endpoint: access.Destination.RemoteEndpoint},
		Account: SecretAccount(&access, "")}
	local := remote
	access.Destination.RemoteEndpoint, access.Destination.Origin = "", "https://api.example"
	local.Launch.Transport, local.Source = "stdio", RecipeSource{Kind: "oci", Image: "image"}
	local.Account = SecretAccount(&access, "TOKEN")
	a, b := CredentialPlan(remote, "connector-remote", "remote"), CredentialPlan(local, "connector-local", "local")
	if !a.Valid() || !b.Valid() || a.Provider != b.Provider || a.Purpose != b.Purpose {
		t.Fatal("the same credential use was incompatible across transports")
	}
	if a.Digest == b.Digest || a.Destination == b.Destination || a.Operation == b.Operation {
		t.Fatal("different recipient permissions shared their binding plan")
	}
	access.Application.Headers = map[string]string{"Authorization": "other_token"}
	local.Account = SecretAccount(&access, "TOKEN")
	if got := CredentialPlan(local, "connector-local", "local"); got.Purpose == b.Purpose {
		t.Fatal("a different credential schema reused the same account purpose")
	}
}

func TestReviewRendersCredentialFormFromApprovedRecipe(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.credential-intake.paired-schema")
	access := ev1.ConnectorAccess{Destination: ev1.ConnectorDestination{Kind: ev1.DestinationHTTPRead, Origin: "https://api.example"},
		Application: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "token"}}}
	requirement := SecretAccount(&access, "TOKEN")
	review := ConnectorReview{Target: "fixture", Recipe: Recipe{Account: requirement}}
	delivery := review.FormDelivery(cv1.ConnectorBinding{Request: "fixture", Owner: "owner"}, "connector", "chat", 60, locale.EN)
	definition := delivery.FormDefinition
	if len(definition.Fields) != 1 || definition.Fields[0].ID != "token" ||
		!reflect.DeepEqual(definition.Screens, definition.StandardScreens(false)) {
		t.Fatal("form did not render the reviewed field and deterministic screens")
	}
}

func TestUnbrandedCredentialRecipientRequiresConfirmation(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-recipient-approval.exact-address")
	access := ev1.ConnectorAccess{Destination: ev1.ConnectorDestination{RemoteEndpoint: "https://api.example/mcp"}}
	recipient := CredentialFormDefinition(Recipe{Account: SecretAccount(&access, "TOKEN")}, nil).Recipient
	if !recipient.Confirm || recipient.Provider != "" || recipient.Authority != "https://api.example" {
		t.Fatalf("unbranded recipient did not require explicit confirmation: %+v", recipient)
	}
	access.Provider = &ev1.ConnectorProvider{Name: "Example", Hosts: []string{"api.example"}}
	recipient = CredentialFormDefinition(Recipe{Account: SecretAccount(&access, "TOKEN")}, nil).Recipient
	if recipient.Confirm {
		t.Fatal("a recipient inside the reviewed provider hosts still required confirmation")
	}
	access.Provider.Hosts = []string{"other.example"}
	recipient = CredentialFormDefinition(Recipe{Account: SecretAccount(&access, "TOKEN")}, nil).Recipient
	if !recipient.Confirm {
		t.Fatal("a recipient outside the reviewed provider hosts did not require confirmation")
	}
}
