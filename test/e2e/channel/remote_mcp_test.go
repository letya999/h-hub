//go:build hhube2e

package channel

import (
	"fmt"
	"slices"
	"testing"
	"time"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestRemoteMCPChecksCurrentReview(t *testing.T) {
	t.Parallel()
	f := newWorkspaceProof(t, "remote-mcp-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["probe","ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.review"]}}`)
	active := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.review"]},"config":{"approvals":{"mode":"ask"}}}`)
	const endpoint = "https://mcp.context7.com/mcp"
	reviewRemoteTools(t, f, active.Digest, remoteFixture{endpoint, endpoint, "docs", "conn_docs_resolve-library-id"})
	f.script("remote-read", []workspaceCheck{{"conn_docs_resolve-library-id", `{"libraryName":"go","query":"write tests in Go"}`, "Context7"}})
	revoked := f.activate("user", `{"grants":{"allow":["tools.use","connectors.review"]},"config":{"approvals":{"mode":"ask"}}}`)
	checkConnectorProjection(t, f, revoked.Digest, "conn_docs_resolve-library-id", false)
}

func TestRemoteMCPRequestsDeclaredCredentials(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-recipe-source.reviewed-pin")
	f := newWorkspaceProof(t, "reviewed-remote-access-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.review"]}}`)
	f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.review"]},"config":{"approvals":{"mode":"ask"}}}`)
	call := workspaceCall{"connectors_begin", `{"recipe":"https://api.githubcopilot.com/mcp","target":"github","auth":"bearer"}`}
	input := f.load("review-remote-credentials", []workspaceStep{{Calls: []workspaceCall{call}},
		{ToolResult: `"state":"pending"`, Respond: "review pending"}})
	f.inject("review-remote-credentials", input, 0)
	f.wait("Connect github with an API key?\nMCP endpoint: https://api.githubcopilot.com/mcp\nCredential fields: api_key")
	f.inject("deny-remote-credentials", "2", f.cursor)
	f.wait("Answer accepted.")
}

func TestRemoteMCPSmitheryConnectsInSameConversation(t *testing.T) {
	t.Parallel()
	f := newWorkspaceProof(t, "smithery-mcp-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["probe","ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.review"]}}`)
	active := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.review"]},"config":{"approvals":{"mode":"ask"}}}`)
	const tool = "conn_grep_searchGitHub"
	reviewRemoteTools(t, f, active.Digest, remoteFixture{
		"https://www.smithery.ai/servers/vercel/grep", "https://mcp.grep.app/", "grep", tool,
	})
	f.script("smithery-read", []workspaceCheck{{tool, `{"query":"func WithTimeout(","repo":"golang/go","path":"src/context/context.go"}`, "golang/go"}})
}

func TestRemoteMCPOAuthReviewsLoginInSameConversation(t *testing.T) {
	t.Parallel()
	f := newWorkspaceProof(t, "remote-oauth-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["probe","ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.review"]}}`)
	f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.review"]},"config":{"approvals":{"mode":"ask"}}}`)
	const link = "https://mcp.postman.com/minimal"
	call := workspaceCall{"connectors_begin", fmt.Sprintf(`{"recipe":%q,"target":"postman"}`, link)}
	input := f.load("remote-postman", []workspaceStep{{Calls: []workspaceCall{call}},
		{ToolResult: `"state":"pending"`, Respond: "review pending"}})
	f.inject("remote-postman", input, 0)
	f.wait("Inspect the MCP tools at " + link)
	f.inject("remote-postman-approved", "1", f.cursor)
	f.wait("Allow browser sign-in for postman?")
	f.inject("remote-postman-login-denied", "2", f.cursor)
	owner := thv1.Client{T: thv1.HTTP{C: httpapi.NewClient(ToolURL, OwnerToken(t, f.scope, "tool-hub"))}}
	list, err := owner.ListConnectors(t.Context(), thv1.ListConnectorsReq{})
	if err != nil || len(list.Connectors) != 1 || list.Connectors[0].Target != "postman" || list.Connectors[0].State != "pending" {
		t.Fatalf("OAuth requirement exposed a connector without a login: %+v, %v", list.Connectors, err)
	}
	checkOfficialPostmanKeyReview(f)
}

func checkOfficialPostmanKeyReview(f *workspaceProof) {
	f.t.Helper()
	const link = "https://registry.modelcontextprotocol.io/v0.1/servers/com.postman%2Fpostman-mcp-server/versions/latest"
	const endpoint = "https://mcp.eu.postman.com/minimal"
	before := f.cursor
	f.script("remote-postman-choose", []workspaceCheck{{"connectors_begin",
		fmt.Sprintf(`{"recipe":%q,"target":"postman-key"}`, link), `"state":"choose_endpoint"`}})
	f.assertNoRequest(before)
	call := workspaceCall{"connectors_begin", fmt.Sprintf(`{"recipe":%q,"target":"postman-key","endpoint":%q,"auth":"bearer"}`, link, endpoint)}
	input := f.load("remote-postman-key", []workspaceStep{{Calls: []workspaceCall{call}},
		{ToolResult: `"state":"pending"`, Respond: "review pending"}})
	f.inject("remote-postman-key", input, 0)
	f.wait("Connect postman-key with an API key?\nMCP endpoint: " + endpoint + "\nCredential fields: api_key")
	f.inject("remote-postman-key-denied", "2", f.cursor)
	f.wait("Answer accepted.")
}

type remoteFixture struct{ link, endpoint, target, tool string }

func reviewRemoteTools(t *testing.T, f *workspaceProof, digest string, remote remoteFixture) {
	t.Helper()
	var reviewed bool
	if err := AdminDB(t, "tool_hub").QueryRowContext(t.Context(), `SELECT EXISTS(SELECT 1 FROM recipe_catalog
		WHERE registry='remote' AND recipe#>>'{packaging,endpoint}'=$1)`, remote.endpoint).Scan(&reviewed); err != nil {
		t.Fatal(err)
	}
	call := workspaceCall{"connectors_begin", fmt.Sprintf(`{"recipe":%q,"target":%q}`, remote.link, remote.target)}
	mark := "remote-" + remote.target
	input := f.load(mark, []workspaceStep{{Calls: []workspaceCall{call}}, {ToolResult: `"state":"pending"`, Respond: "review pending"}})
	f.inject(mark, input, 0)
	f.wait("Inspect the MCP tools at " + remote.endpoint)
	checkConnectorProjection(t, f, digest, remote.tool, false)
	f.inject(mark+"-approved", "1", f.cursor)
	if !reviewed {
		f.wait("Expose these tools from " + remote.target + "?")
		checkConnectorProjection(t, f, digest, remote.tool, false)
		f.inject(mark+"-tools-approved", "1", f.cursor)
		f.wait("Answer accepted.")
	} else {
		f.wait("Connector connected. Its tools are available")
	}
	c, token := probeClient(t, f, digest)
	testkit.Poll(t, 30*time.Second, 200*time.Millisecond, func() bool {
		p, err := c.Projection(t.Context(), thv1.ProjectionReq{Run: token, Digest: digest})
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(p.Core, func(def thv1.ToolInfo) bool { return def.Name == remote.tool })
	})
}
