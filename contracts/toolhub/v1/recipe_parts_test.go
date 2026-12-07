package v1

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestStructuredRecipeRefusesUnreviewedDelivery(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-recipe-contract.evidenced-recipe")
	for _, tc := range []struct {
		name   string
		mutate func(*Recipe)
	}{
		{"unknown transport", func(r *Recipe) { r.Launch.Transport = "adapter:custom" }},
		{"missing recipient", func(r *Recipe) { r.Access().Destination.RemoteEndpoint = "" }},
		{"different delivery", func(r *Recipe) { r.Access().Application.Environment = map[string]string{"TOKEN": "api_key"} }},
		{"invented field", func(r *Recipe) { r.Account.Fields = RecipeFields([]string{"invented"}) }},
		{"different endpoint", func(r *Recipe) { r.Source.Endpoint = "https://other.example.com/mcp" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			const endpoint = "https://example.com/mcp"
			draft, err := DraftCatalogRecipe(ev1.CatalogRecord{Source: "remote", Name: "fixture", Version: "1", RemoteURL: endpoint,
				Access: &ev1.ConnectorAccess{Destination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: endpoint},
					Application: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "api_key"}}}}, ev1.Image{})
			if err != nil || !draft.Compatible() || draft.Source.URL != endpoint {
				t.Fatalf("declared HTTPS recipe refused: %v", err)
			}
			tc.mutate(&draft)
			testkit.Deny(t, "adr.connector-recipe-contract.evidenced-recipe", !draft.Compatible())
		})
	}
}

func TestStoredSupersededRecipesDoNotDecode(t *testing.T) {
	t.Parallel()
	const recipe = `{"registry":"remote","name":"clock","version":"1","source":{"kind":"remote","endpoint":"https://peer.example/mcp"},"launch":{"transport":"streamable-http"},"inventory":{"tools":{"read":"connectors.use"}}}`
	if good, err := DecodeRecipe([]byte(recipe)); err != nil || !good.Compatible() {
		t.Fatalf("current recipe is invalid: %+v, %v", good, err)
	}
	stale := map[string]string{
		"requirements": `[{"id":"oauth"}]`,
		"packaging":    `{"kind":"remote"}`,
		"transport":    `"remote-mcp"`,
		"executor":     `"remote-mcp"`,
	}
	for key, value := range stale {
		raw := strings.TrimSuffix(recipe, "}") + fmt.Sprintf(`,%q:%s}`, key, value)
		_, err := DecodeRecipe([]byte(raw))
		if cause := errors.Unwrap(err); cause == nil || !strings.Contains(cause.Error(), fmt.Sprintf("unknown field %q", key)) {
			t.Errorf("retired field %q should be refused explicitly: %v", key, err)
		}
	}
}

func TestReviewedFieldModePreservesSourceRule(t *testing.T) {
	t.Parallel()
	access := &ev1.ConnectorAccess{Destination: ev1.ConnectorDestination{Kind: ev1.DestinationHTTPRead, Origin: "https://fixture.example", Paths: []string{"/data"}},
		Application: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "token", "X-Org": "org", "X-Region": "region"}},
		Verification: &ev1.ConnectorVerification{Path: "/proof", AccountKey: "account", PermissionKey: "permission", Permission: "read",
			Skippable: []string{"org"}, Optional: []string{"region"}, SourceRules: map[string]string{"org": "required", "region": "optional"}}}
	if !access.Valid() {
		t.Fatal("reviewed access must allow the declared trial and optional headers")
	}
	fields := CredentialFormDefinition(Recipe{Account: SecretAccount(access, "")}, nil).Fields
	if fields[0].ID != "org" || fields[0].SourceRule != "required" || fields[0].Mode != "probe" ||
		fields[1].ID != "region" || fields[1].SourceRule != "optional" || fields[1].Mode != "optional" || fields[1].Required ||
		fields[2].ID != "token" || !fields[2].Required {
		t.Fatalf("field modes did not reflect the reviewed credential policy: %+v", fields)
	}
}
