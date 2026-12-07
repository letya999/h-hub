//go:build hhube2e

package channel

import (
	"crypto/rand"
	"fmt"
	"strings"
	"testing"

	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

const publicClockCatalog = "https://github.com/stacklok/toolhive-catalog/tree/main/registries/toolhive/servers/time"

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
	f.script("search-catalog-clock", []workspaceCheck{{"connectors_search", `{"query":"io.github.stacklok/time"}`, "/time/server.json"}})
	approvePublicClock(t, f, publicClockCatalog, granted.Digest)
	checkConnectorProjection(t, f, granted.Digest, projected, true)
	approveTestConnectorWrite(t, f, granted.Digest, "get_current_time", workspaceCheck{projected, `{"timezone":"Asia/Tokyo"}`, "+09:00"})
	approveConnectorRestart(f, "publicclock")
	approveTestConnectorWrite(t, f, granted.Digest, "get_current_time", workspaceCheck{projected, `{"timezone":"UTC"}`, "+00:00"})
	deleteConnectorAndVerifyZero(t, f, granted.Digest, "publicclock", projected)
	const packagePage = "https://github.com/stacklok/dockyard/pkgs/container/dockyard%2Fuvx%2Fmcp-server-time?tag=2026.11.27"
	approvePublicClock(t, f, packagePage, granted.Digest)
	approveTestConnectorWrite(t, f, granted.Digest, "get_current_time", workspaceCheck{projected, `{"timezone":"Asia/Tokyo"}`, "+09:00"})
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

func approvePublicClock(t *testing.T, f *workspaceProof, source, digest string) {
	t.Helper()
	mark := "catalog-clock"
	args := fmt.Sprintf(`{"recipe":%q,"target":"publicclock"}`, source)
	if strings.Contains(source, "/pkgs/container/") {
		mark = "github-package-clock"
	} else if !strings.HasPrefix(source, "https://") {
		mark = "oci-clock"
		args = fmt.Sprintf(`{"recipe":%q,"source":%q,"target":"publicclock"}`, source, publicClockCatalog)
	}
	input := f.load(mark, []workspaceStep{
		{Calls: []workspaceCall{{"connectors_begin", args}}},
		{ToolResult: `"state":"pending"`, Respond: "review pending"},
	})
	f.inject(mark, input, 0)
	f.wait("toolhive:io.github.stacklok/time@1.0.0")
	checkConnectorProjection(t, f, digest, "conn_publicclock_get_current_time", false)
	f.inject(mark+"-approved", "1", f.cursor)
	f.wait("Connector connected. Its tools are available")
}
