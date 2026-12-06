package v1

import (
	"strings"
	"testing"

	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestGitSourceRequiresAnUnambiguousReviewedRevision(t *testing.T) {
	t.Parallel()
	const proof = "adr.connector-recipe-contract.evidenced-recipe"
	testkit.Req(t, proof)
	commit, alternate := strings.Repeat("a", 40), strings.Repeat("b", 40)
	const upstream = "https://github.com/Example/Tool"
	const archive = "https://codeload.github.com/Example/Tool/tar.gz/"
	one := Recipe{Digest: "first", Source: archive + commit, Packaging: RecipePackaging{Kind: "git", Commit: commit}}
	two := Recipe{Digest: "second", Source: archive + alternate, Packaging: RecipePackaging{Kind: "git", Commit: alternate}}
	repository, revision := GitSourceLink(upstream + "/tree/" + commit)
	got, err := ReviewedGitRecipe([]Recipe{one, two}, repository, revision)
	if err != nil || got.Digest != one.Digest {
		t.Fatalf("exact reviewed revision was not selected: %q, %v", got.Digest, err)
	}
	_, ambiguous := ReviewedGitRecipe([]Recipe{one, two}, repository, "")
	_, moved := ReviewedGitRecipe([]Recipe{one}, repository, alternate)
	_, branch := ReviewedGitRecipe([]Recipe{one}, repository, "main")
	testkit.Deny(t, proof, herrors.CodeOf(ambiguous) == herrors.CodeConflict)
	testkit.Deny(t, proof, herrors.CodeOf(moved) == herrors.CodeNotFound)
	testkit.Deny(t, proof, herrors.CodeOf(branch) == herrors.CodeInvalid)
	if other, _ := GitSourceLink("https://github.com/stacklok/toolhive-catalog/tree/main/registries/toolhive/servers/time"); other != "" {
		t.Fatal("a published catalog entry was reclassified as a source repository")
	}
}

func TestExternalConnectorAddressesRequireSourceResolution(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"ghcr.io/example/clock", "docker.io/example/clock", "https://github.com/example/clock", "http://example.org/mcp"} {
		args := ConnectorArgs{Recipe: source}
		if !ExternalRecipeSource(source) || !args.ValidSourceOptions(false) {
			t.Errorf("source %q was routed to stored recipes", source)
		}
		args.Action = "review"
		if args.ValidSourceOptions(false) {
			t.Errorf("source %q accepted a stored-recipe action", source)
		}
	}
}
