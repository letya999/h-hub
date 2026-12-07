//go:build hhube2e

package channel

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

const cliFixtureImage = "docker.io/library/alpine@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab"

func importReadOnlyCommand(t *testing.T, recipe thv1.Recipe, name string) {
	t.Helper()
	recipe.Inventory.ReadOnly = []string{name}
	recipe.Digest = recipe.ContentDigest()
	request := thv1.RecipeImportReq{Artifact: &thv1.RecipeArtifact{Recipe: recipe}}
	if _, err := operatorPackageClient(t).RecipeImport(t.Context(), request); err != nil {
		t.Fatal(err)
	}
}

func TestReviewedCLIBindsOnlyDeclaredWorkerArguments(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.command-recipes.bounded-call")
	admin := operatorPackageClient(t)
	ref := "command:cli-echo-" + Nonce + "@1"
	plan := thv1.CLIRecipe{Image: cliFixtureImage, Tool: "read_label", ReadOnly: true,
		Launch: wv1.CommandTemplate{Argv: []string{"/bin/echo", "{label}"}, TimeoutMillis: 4000, OutputBytes: 12,
			Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["label"],"properties":{"label":{"type":"string","pattern":"^[a-z ]+$"}}}`)}}
	if imported, err := admin.RecipeImport(t.Context(), thv1.RecipeImportReq{Ref: ref, CLI: &plan}); err != nil || !imported.Recipe.Compatible() {
		t.Fatalf("reviewed CLI import failed: %v", err)
	}
	f := newWorkspaceProof(t, "reviewed-cli-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]}}`)
	active := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]},"tools":{"connectors":["clitest"]}}`)
	input := f.load("connect-reviewed-cli", []workspaceStep{
		{Calls: []workspaceCall{{"connectors_begin", fmt.Sprintf(`{"recipe":%q,"target":"clitest"}`, ref)}}},
		{ToolResult: `"state":"pending"`, Respond: "CLI recipe confirmation pending."},
	})
	f.chat("connect-reviewed-cli", input, ref)
	f.inject("approve-cli", "1", f.cursor)
	f.wait("Installing clitest — connected")
	const tool = "conn_clitest_read_label"
	f.script("run-reviewed-cli", []workspaceCheck{{tool, `{"label":"reviewed cli beyond the limit"}`, `"stdout":"reviewed cli"`}})
	client, run := probeClient(t, f, active.Digest)
	output, err := invokeConnectorTool(t, client, run, active.Digest, tool, `{"label":"unexpected;parameter"}`)
	testkit.Deny(t, "adr.command-recipes.bounded-call", herrors.CodeOf(err) == herrors.CodeInvalid && !strings.Contains(string(output), "unexpected"))
}
