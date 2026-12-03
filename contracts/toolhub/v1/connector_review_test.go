package v1

import (
	"strings"
	"testing"

	"github.com/letya999/h-hub/shared/locale"
)

func TestInstalledRecipeApprovalNamesTheExactRevision(t *testing.T) {
	t.Parallel()
	const digest = "approved-digest"
	argv := strings.Repeat("program-data", 300)
	recipe := Recipe{Registry: "command", Name: "fixture", Version: "1", Digest: digest, Transport: "adapter:cli",
		Packaging: RecipePackaging{Kind: "oci", Image: "pinned-image"}, Launch: RecipeLaunch{Argv: []string{"/bin/echo", argv}}}
	review := ConnectorReview{Target: "fixture", Passport: "live-passport", Installed: true, Recipe: recipe}
	key, prompt, err := review.Preview(locale.FromCode("en"))
	if err != nil || strings.Contains(key, argv) || !strings.Contains(prompt, recipe.Ref()) {
		t.Fatalf("installed recipe did not produce a bounded approval: %v", err)
	}
	got, err := DecodeConnectorReview(key)
	if err != nil || got.Recipe.Ref() != recipe.Ref() || got.Recipe.Digest != digest || !got.Installed {
		t.Fatalf("approval did not bind the exact recipe revision: %v", err)
	}
}
