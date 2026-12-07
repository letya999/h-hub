//go:build hhube2e

package channel

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRemoteInventoryChangeWithdrawsTheConnector(t *testing.T) {
	t.Parallel()
	const invariant = "adr.mcp-inventory-admission.review-boundary"
	const endpoint = "https://mcp-inventory-proof.mcp.hhub.invalid/mcp"
	const target, tool = "inventory", "conn_inventory_read"
	testkit.Req(t, invariant)
	var calls atomic.Int32
	server := mcp.NewServer(&mcp.Implementation{Name: "mcp-inventory-proof", Version: "1"}, nil)
	add := func(name string) {
		mcp.AddTool(server, &mcp.Tool{Name: name, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			calls.Add(1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "approved inventory result"}}}, nil, nil
		})
	}
	add("read")
	serveConnectorSocket(t, "mcp-inventory-proof", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	f, digest := onboardingOwner(t, "mcp-inventory-"+Nonce, `["inventory","inventory2"]`)
	reviewRemoteTools(t, f, digest, remoteFixture{endpoint, endpoint, target, tool})
	f.script("inventory-before-change", []workspaceCheck{{tool, "{}", "approved inventory result"}})
	previous := calls.Load()
	add("unreviewed")
	client, run := probeClient(t, f, digest)
	_, err := invokeConnectorTool(t, client, run, digest, tool, "{}")
	testkit.Deny(t, invariant, herrors.CodeOf(err) == herrors.CodeStale && previous > 0 && calls.Load() == previous)
	checkConnectorProjection(t, f, digest, tool, false)
	checkConnectorProjection(t, f, digest, "conn_inventory_unreviewed", false)
	owner := thv1.Client{T: thv1.HTTP{C: httpapi.NewClient(ToolURL, OwnerToken(t, f.scope, "tool-hub"))}}
	list, err := owner.ListConnectors(t.Context(), thv1.ListConnectorsReq{})
	if err != nil || len(list.Connectors) != 1 || list.Connectors[0].State != "review-stale" {
		t.Fatalf("changed connector did not wait for review: %+v (%v)", list.Connectors, err)
	}
	approveRevisedInventory(t, f, digest, list.Connectors[0].Recipe)
	checkConnectorProjection(t, f, digest, tool, false)
}

func approveRevisedInventory(t *testing.T, f *workspaceProof, digest, recipe string) {
	t.Helper()
	const target = "inventory2"
	input := f.load("recheck-inventory", []workspaceStep{
		{Calls: []workspaceCall{{"connectors_begin", fmt.Sprintf(`{"recipe":%q,"target":%q,"action":"review"}`, recipe, target)}}},
		{ToolResult: `"state":"pending"`, Respond: "New inventory review requested."},
	})
	f.chat("recheck-inventory", input, "Inspect the MCP tools at https://mcp-inventory-proof.mcp.hhub.invalid/mcp")
	f.inject("approve-inventory-inspection", "1", f.cursor)
	f.wait("Expose these tools from " + target + "?")
	const tool = "conn_inventory2_unreviewed"
	checkConnectorProjection(t, f, digest, tool, false)
	f.inject("approve-revised-inventory", "1", f.cursor)
	awaitMockFormTool(t, f, digest, tool)
	f.script("inventory-approved-again", []workspaceCheck{{tool, "{}", "approved inventory result"}})
}
