package v1

import (
	"encoding/json"
	"errors"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestStoredFlatCredentialRecipeRequiresNewReview(t *testing.T) {
	t.Parallel()
	flats := map[string]string{
		"access": `{"registry":"remote","name":"clock","version":"1","executor":"remote-mcp","remote_url":"https://example.com/mcp","access":{"remote_endpoint":"https://example.com/mcp","headers":{"Authorization":"api_key"}},"secret_fields":["api_key"],"digest":"old-approval"}`,
		"oauth":  `{"registry":"remote","name":"clock","version":"1","executor":"remote-mcp","remote_url":"https://example.com/mcp","oauth":{"resource":"https://example.com/mcp"},"secret_fields":[],"digest":"old-approval"}`,
	}
	for part, flat := range flats {
		recipe, err := DecodeRecipe([]byte(flat))
		if err == nil {
			t.Fatalf("a flat %s credential recipe recovered its previous approval: %+v", part, recipe)
		}
		var refusal *herrors.Error
		if !errors.As(err, &refusal) || refusal.Code != herrors.CodeInvalid || refusal.Key != "err.connector-needs-review" || refusal.Args["part"] != "access" {
			t.Fatalf("flat credential %s did not fail as a reviewable access defect: %v", part, err)
		}
	}
}

func TestStructuredRecipeRefusesUnreviewedDelivery(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-recipe-contract.evidenced-recipe")
	for _, tc := range []struct {
		name   string
		mutate func(*Recipe)
	}{
		{"unknown transport", func(r *Recipe) { r.Transport = "adapter:custom" }},
		{"missing recipient", func(r *Recipe) { r.Requirements[0].Recipient.Destination = "" }},
		{"different delivery", func(r *Recipe) { r.Requirements[0].Delivery.Kind = "file" }},
		{"invented field", func(r *Recipe) { r.Requirements[0].Fields = RecipeFields([]string{"invented"}) }},
		{"changed scope", func(r *Recipe) { r.Requirements[0].Scope = "other" }},
		{"different endpoint", func(r *Recipe) { r.Packaging.Endpoint = "https://other.example.com/mcp" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			const endpoint = "https://example.com/mcp"
			draft, err := DraftCatalogRecipe(ev1.CatalogRecord{Source: "remote", Name: "fixture", Version: "1", RemoteURL: endpoint,
				Access: &ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: endpoint},
					ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "api_key"}}}}, ev1.Image{})
			if err != nil || !draft.Compatible() || draft.Source != endpoint {
				t.Fatalf("declared HTTPS recipe refused: %v", err)
			}
			tc.mutate(&draft)
			testkit.Deny(t, "adr.connector-recipe-contract.evidenced-recipe", !draft.Compatible())
		})
	}
}

func TestStoredProviderCommandRequiresNewReview(t *testing.T) {
	t.Parallel()
	var recipe Recipe
	raw := []byte(`{"registry":"command","name":"old","version":"1","transport":"adapter:cli","packaging":{"kind":"remote"},"launch":{"command":{"operation":"CLITransport","provider":"github","repo":"user/repo"}},"digest":"approved"}`)
	if err := json.Unmarshal(raw, &recipe); err != nil || recipe.Digest != "approved" || recipe.Compatible() {
		t.Fatalf("old command must remain readable but ineligible for execution: %+v, %v", recipe, err)
	}
}

func TestReviewedFieldModePreservesSourceRule(t *testing.T) {
	t.Parallel()
	access := &ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationHTTPRead, Origin: "https://fixture.example", Paths: []string{"/data"}},
		ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "token", "X-Org": "org", "X-Region": "region"}},
		Verification: &ev1.ConnectorVerification{Path: "/proof", AccountKey: "account", PermissionKey: "permission", Permission: "read",
			Skippable: []string{"org"}, Optional: []string{"region"}, SourceRules: map[string]string{"org": "required", "region": "optional"}}}
	if !access.Valid() {
		t.Fatal("reviewed access must allow the declared trial and optional headers")
	}
	fields := CredentialFormDefinition(Recipe{Requirements: []RecipeRequirement{HTTPRequirement(access, "")}}, nil).Fields
	if fields[0].ID != "org" || fields[0].SourceRule != "required" || fields[0].Mode != "probe" ||
		fields[1].ID != "region" || fields[1].SourceRule != "optional" || fields[1].Mode != "optional" || fields[1].Required ||
		fields[2].ID != "token" || !fields[2].Required {
		t.Fatalf("field modes did not reflect the reviewed credential policy: %+v", fields)
	}
}
