package v1

import (
	"strings"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
)

// A release ships its recipes under the platform registry. A reviewed CLI
// recipe that takes a builtin credential must survive that rename, or the
// shipped folder refuses the very recipes it exists to carry.
func TestShippedCLIRecipeKeepsItsBuiltinCredential(t *testing.T) {
	t.Parallel()
	recipe := Recipe{Registry: "operator", Name: "cli-proof", Version: "1",
		Packaging: RecipePackaging{Kind: "oci", Image: "registry.example/cli@sha256:" + strings.Repeat("a", 64)},
		Transport: "adapter:cli",
		Launch:    RecipeLaunch{Argv: []string{"/usr/bin/tool", "check"}, Hosts: []string{"localhost"}},
		Inventory: RecipeInventory{Tools: map[string]string{"tool_check": "tools.use"}},
		Requirements: []RecipeRequirement{{ID: "builtin-cli",
			Fields:   []RecipeField{{ID: "TOOL_TOKEN", Kind: "text", Required: true, Sensitive: true, Max: 2048, Label: cv1.CredentialFieldLabel("TOOL_TOKEN")}},
			Delivery: RecipeDelivery{Kind: "builtin-cli", Builtin: "cred://builtin/platform/cli-proof"}}}}
	if !recipe.Compatible() {
		t.Fatal("an operator CLI recipe was refused before shipping")
	}
	recipe.Registry = "platform"
	if !recipe.Compatible() {
		t.Fatal("the shipped registry rename made the builtin credential unusable")
	}
}
