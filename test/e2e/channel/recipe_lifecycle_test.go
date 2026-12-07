//go:build hhube2e

package channel

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestPublishedRecipeServesTwoOwners(t *testing.T) {
	t.Parallel()
	const invariant = "adr.platform-recipe-lifecycle.reviewed-once"
	testkit.Req(t, invariant)
	firstKey, secondKey := rand.Text(), rand.Text()
	const peerName = "recipe-evidence-proof"
	peer := serveFormMCP(t, formPeer{name: peerName, header: "Bearer " + firstKey})
	recipe := lifecycleRemoteRecipe(t, "https://"+peerName+".mcp.hhub.invalid/mcp")
	first, firstDigest := recipeLifecycleOwner(t, "recipe-reviewer-"+Nonce, "first", true)
	second, secondDigest := recipeLifecycleOwner(t, "recipe-installer-"+Nonce, "second", false)
	client, run := probeClient(t, second, secondDigest)
	args := fmt.Sprintf(`{"recipe":%q,"target":"second"}`, recipe.Ref())
	_, err := invokeConnectorTool(t, client, run, secondDigest, "connectors_begin", args)
	testkit.Deny(t, invariant, herrors.CodeOf(err) == herrors.CodeForbidden)
	installLifecycleRecipe(t, first, lifecycleInstall{ref: recipe.Ref(), target: "first", digest: firstDigest,
		key: firstKey, prompt: "Connect first with an API key?"})
	peer.accepted.Store("Bearer " + secondKey)
	installLifecycleRecipe(t, second, lifecycleInstall{ref: recipe.Ref(), target: "second", digest: secondDigest,
		key: secondKey, prompt: "Connect local target second with reviewed recipe"})
	peer.accepted.Store("Bearer " + firstKey)
	assertPendingRecipeRevision(t, first, recipe)
	first.script("earlier-recipe-still-live", []workspaceCheck{{"conn_first_verified_value", "{}", "credential-verified-in-mock"}})
	peer.accepted.Store("Bearer " + secondKey)
	second.script("other-owner-still-live", []workspaceCheck{{"conn_second_verified_value", "{}", "credential-verified-in-mock"}})
}

func recipeLifecycleOwner(t *testing.T, owner, target string, review bool) (*workspaceProof, string) {
	t.Helper()
	f := newWorkspaceProof(t, owner)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["probe","ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]}}`)
	grants := []string{"tools.use", "connectors.manage", "connectors.use"}
	if review {
		grants = append(grants, "connectors.review")
	}
	raw, err := json.Marshal(grants)
	if err != nil {
		t.Fatal(err)
	}
	active := f.activate("user", fmt.Sprintf(`{"grants":{"allow":%s},"config":{"approvals":{"mode":"ask"}},"tools":{"connectors":[%q]}}`, raw, target))
	return f, active.Digest
}

func lifecycleRemoteRecipe(t *testing.T, endpoint string) thv1.Recipe {
	t.Helper()
	access := ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: endpoint},
		ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "api_key"}},
		Verification:         &ev1.ConnectorVerification{Path: "/permission", AccountKey: "account", PermissionKey: "permission", Permission: "fixture.read"}}
	r := thv1.Recipe{Registry: "remote", Name: "review-once-" + Nonce, Version: "1", Source: endpoint,
		Transport: "streamable-http", Packaging: thv1.RecipePackaging{Kind: "remote", Endpoint: endpoint},
		Inventory:    thv1.RecipeInventory{Tools: map[string]string{"verified_value": "connectors.manage"}, ReadOnly: []string{"verified_value"}},
		Requirements: []thv1.RecipeRequirement{thv1.HTTPRequirement(&access, "")}}
	return importLifecycleRecipe(t, r)
}

func importLifecycleRecipe(t *testing.T, recipe thv1.Recipe) thv1.Recipe {
	t.Helper()
	recipe.Digest = recipe.ContentDigest()
	res, err := operatorPackageClient(t).RecipeImport(t.Context(), thv1.RecipeImportReq{Artifact: &thv1.RecipeArtifact{Recipe: recipe}})
	if err != nil {
		t.Fatal(err)
	}
	return res.Recipe
}

type lifecycleInstall struct{ ref, target, digest, key, prompt string }

func installLifecycleRecipe(t *testing.T, f *workspaceProof, install lifecycleInstall) {
	t.Helper()
	beginLifecycleRecipe(f, install.ref, install.target, install.prompt)
	f.inject("connection-approved", "1", f.cursor)
	link := awaitMockForm(t, f)
	submitMockForm(t, link, "http://"+link.Host, map[string]string{"api_key": install.key}, http.StatusNoContent)
	tool := "conn_" + install.target + "_verified_value"
	awaitMockFormTool(t, f, install.digest, tool)
	f.script("own-credential-"+install.target, []workspaceCheck{{tool, "{}", "credential-verified-in-mock"}})
}

func beginLifecycleRecipe(f *workspaceProof, ref, target, prompt string) {
	f.t.Helper()
	call := workspaceCall{"connectors_begin", fmt.Sprintf(`{"recipe":%q,"target":%q}`, ref, target)}
	mark := "connect-" + target
	input := f.load(mark, []workspaceStep{{Calls: []workspaceCall{call}}, {ToolResult: `"state":"pending"`, Respond: "approval pending"}})
	f.chat(mark, input, prompt)
}

func assertPendingRecipeRevision(t *testing.T, f *workspaceProof, published thv1.Recipe) {
	t.Helper()
	next := published
	access := *next.Access()
	verification := *access.Verification
	verification.Path = "/permission-v2"
	access.Verification = &verification
	next.Requirements = []thv1.RecipeRequirement{thv1.HTTPRequirement(&access, "")}
	draft := importLifecycleRecipe(t, next)
	if draft.Ref() == published.Ref() {
		t.Fatal("changed source reused the published reference")
	}
	beginLifecycleRecipe(f, draft.Ref(), "next", "Changes since the published recipe: verification")
	f.inject("decline-next", "2", f.cursor)
}
