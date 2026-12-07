//go:build hhube2e

package channel

import (
	"crypto/rand"
	"fmt"
	"testing"

	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestCatalogLinkConnectsInSameConversation(t *testing.T) {
	t.Parallel()
	const invariant = "adr.connector-catalog.review-required"
	testkit.Req(t, "cap.connectors.review", invariant)
	f := newWorkspaceProof(t, "catalog-link-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["probe","ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]}}`)
	without := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.use"]},"config":{"approvals":{"mode":"auto"}},"tools":{"connectors":["publicclock"]}}`)
	const projected = "conn_publicclock_get_current_time"
	checkConnectorProjection(t, f, without.Digest, projected, false)
	unreviewed := fmt.Sprintf(`{"recipe":"https://example.com/mcp/%s","target":"unreviewed"}`, rand.Text())
	c, run := probeClient(t, f, without.Digest)
	if _, err := invokeConnectorTool(t, c, run, without.Digest, "connectors_begin", unreviewed); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("ordinary binding grant could stage a fresh recipe: %v", err)
	}
	testkit.Deny(t, "cap.connectors.review", true)
	granted := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]},"config":{"approvals":{"mode":"auto"}},"tools":{"connectors":["publicclock"]}}`)
	fresh := f.load("fresh-catalog-entry", []workspaceStep{
		{Calls: []workspaceCall{{"connectors_begin", unreviewed}}},
		{ToolResult: `"state":"pending"`, Respond: "review pending"},
	})
	f.inject("fresh-catalog-entry", fresh, 0)
	f.wait("Inspect the MCP tools at ")
	db := AdminDB(t, "tool_hub")
	var published int
	err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM connector_slots WHERE owner=$1 AND space=$2`, f.scope.Owner, f.scope.Space).Scan(&published)
	testkit.Deny(t, invariant, err == nil && published == 0)
	f.inject("decline-fresh-catalog-entry", "2", f.cursor)
	f.wait("Answer accepted.")
	clock := importReferenceRecipe(t, "reference-time")
	approveConnector(f, "catalog-clock", clock.Ref(), "publicclock")
	checkConnectorProjection(t, f, granted.Digest, projected, true)
	f.script("read-catalog-clock", []workspaceCheck{{projected, `{"timezone":"UTC"}`, "+00:00"}})
	deleteConnectorAndVerifyZero(t, f, granted.Digest, "publicclock", projected)
}

func TestDockerCatalogConnectsInSameConversation(t *testing.T) {
	t.Parallel()
	f := newWorkspaceProof(t, "docker-catalog-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["probe","ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]}}`)
	active := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]},"config":{"approvals":{"mode":"ask"}},"tools":{"connectors":["dockerthought"]}}`)
	const projected = "conn_dockerthought_sequentialthinking"
	input := f.load("docker-catalog-begin", []workspaceStep{{Calls: []workspaceCall{{"connectors_begin", `{"recipe":"https://hub.docker.com/mcp/server/sequentialthinking/overview","target":"dockerthought"}`}}},
		{ToolResult: `"state":"pending"`, Respond: "review pending"}})
	f.inject("docker-catalog-begin", input, 0)
	f.wait("sequentialthinking")
	checkConnectorProjection(t, f, active.Digest, projected, false)
	f.inject("docker-catalog-approved", "1", f.cursor)
	f.wait("Connector connected. Its tools are available")
	approveTestConnectorWrite(t, f, active.Digest, "sequentialthinking", workspaceCheck{projected,
		`{"thought":"Read the Docker catalog proof","thoughtNumber":1,"totalThoughts":1,"nextThoughtNeeded":false}`, "thoughtHistoryLength"})
}
