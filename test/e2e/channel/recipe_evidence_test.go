//go:build hhube2e

package channel

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

const recipeEvidence = "adr.connector-recipe-contract.evidenced-recipe"

func TestConnectorReviewRejectsMissingOrChangedEvidence(t *testing.T) {
	t.Parallel()
	testkit.Req(t, recipeEvidence)
	f := newWorkspaceProof(t, "recipe-evidence-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]}}`)
	active := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.review"]}}`)
	refuseUnsupportedRecipeEvidence(t, f, active.Digest)
	refuseChangedRecipeRevision(t, f)
	var workers, connectors int
	if err := AdminDB(t, "spawn_controller").QueryRowContext(t.Context(),
		`SELECT count(*) FROM intents WHERE space=$1 AND kind='worker'`, f.scope.Space).Scan(&workers); err != nil {
		t.Fatal(err)
	}
	if err := AdminDB(t, "tool_hub").QueryRowContext(t.Context(),
		`SELECT count(*) FROM connectors WHERE space=$1`, f.scope.Space).Scan(&connectors); err != nil {
		t.Fatal(err)
	}
	testkit.Deny(t, recipeEvidence, workers == 0 && connectors == 0)
}

func TestConnectorReviewDoesNotRequireModelDraft(t *testing.T) {
	t.Parallel()
	testkit.Req(t, recipeEvidence)
	f, digest := onboardingOwner(t, "deterministic-recipe-"+Nonce, `["deterministic"]`)
	draft := gitCLIRecipe(nil)
	ref := "command:deterministic-recipe-" + Nonce + "@1"
	if _, err := operatorPackageClient(t).RecipeImport(t.Context(), thv1.RecipeImportReq{Ref: ref, CLI: &draft}); err != nil {
		t.Fatal(err)
	}
	client, run := probeClient(t, f, digest)
	args := fmt.Sprintf(`{"recipe":%q,"target":"deterministic"}`, ref)
	out, err := invokeConnectorTool(t, client, run, digest, "connectors_begin", args)
	if err != nil || !strings.Contains(string(out), `"state":"pending"`) {
		t.Fatalf("approved declaration could not reach review without a model draft: %v", err)
	}
}

func TestConnectorReviewRefusesCredentialWithoutReviewedProbe(t *testing.T) {
	t.Parallel()
	testkit.Req(t, recipeEvidence)
	f, digest := onboardingOwner(t, "missing-probe-"+Nonce, `["missing-probe"]`)
	client, run := probeClient(t, f, digest)
	const args = `{"recipe":"https://recipe-evidence-proof.mcp.hhub.invalid/mcp","target":"missing-probe","auth":"bearer"}`
	_, err := invokeConnectorTool(t, client, run, digest, "connectors_begin", args)
	testkit.Deny(t, recipeEvidence, herrors.CodeOf(err) == herrors.CodeForbidden)
	f.assertNoRequest(f.cursor)
}

func refuseUnsupportedRecipeEvidence(t *testing.T, f *workspaceProof, digest string) {
	t.Helper()
	client, run := probeClient(t, f, digest)
	before := f.cursor
	for _, name := range []string{"unknownadapter", "missingrecipient"} {
		recipe, err := gitCLIRecipe(nil).Draft(name+"-"+Nonce, "1")
		if err != nil {
			t.Fatal(err)
		}
		if name == "unknownadapter" {
			recipe.Launch.Transport = "adapter:missing-fixture"
		} else {
			recipe.Access().Destination.Origin = ""
		}
		recipe.Digest = "fixture-" + name
		raw, err := json.Marshal(recipe)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := AdminDB(t, "tool_hub").ExecContext(t.Context(),
			`INSERT INTO recipe_catalog(registry,name,version,digest,recipe) VALUES($1,$2,$3,$4,$5)`,
			recipe.Registry, recipe.Name, recipe.Version, recipe.Digest, raw); err != nil {
			t.Fatal(err)
		}
		args := fmt.Sprintf(`{"recipe":%q,"target":%q}`, recipe.Ref(), name)
		_, err = invokeConnectorTool(t, client, run, digest, "connectors_begin", args)
		testkit.Deny(t, recipeEvidence, herrors.CodeOf(err) == herrors.CodeForbidden)
	}
	f.assertNoRequest(before)
}

func refuseChangedRecipeRevision(t *testing.T, f *workspaceProof) {
	t.Helper()
	draft := gitCLIRecipe(nil)
	name := "stale-evidence-" + Nonce
	ref := "command:" + name + "@1"
	admin := operatorPackageClient(t)
	if _, err := admin.RecipeImport(t.Context(), thv1.RecipeImportReq{Ref: ref, CLI: &draft}); err != nil {
		t.Fatal(err)
	}
	calls := []workspaceCall{{"connectors_begin", fmt.Sprintf(`{"recipe":%q,"target":"stale"}`, ref)}}
	pending := f.load("stale-recipe", []workspaceStep{{Calls: calls}, {ToolResult: `"state":"pending"`, Respond: "Pending review."}})
	f.chat("stale-recipe", pending, gitPeerOrigin)
	db := AdminDB(t, "tool_hub")
	if _, err := db.ExecContext(t.Context(), `UPDATE recipe_catalog SET digest=$1, recipe=jsonb_set(recipe,'{digest}',to_jsonb($1::text))
		WHERE registry='command' AND name=$2 AND version='1'`, "superseded-"+Nonce, name); err != nil {
		t.Fatal(err)
	}
	before := f.cursor
	f.inject("accept-stale-recipe", "1", before)
	f.wait("The connector could not be connected with this approval.")
	f.assertNoRequest(before)
	testkit.Deny(t, recipeEvidence, true)
}
