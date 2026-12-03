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

func TestCatalogLinkConnectsInSameConversation(t *testing.T) {
	t.Parallel()
	const invariant = "adr.connector-catalog.review-required"
	testkit.Req(t, "cap.connectors.review", invariant)
	f := newWorkspaceProof(t, "catalog-link-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["probe","ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.review"]}}`)
	without := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage"]},"config":{"approvals":{"mode":"auto"}}}`)
	const url = "https://github.com/stacklok/toolhive-catalog/tree/main/registries/toolhive/servers/time"
	const projected = "conn_publicclock_get_current_time"
	checkConnectorProjection(t, f, without.Digest, projected, false)
	// A direct endpoint has its own recipe ID and needs no network call before review.
	unreviewed := fmt.Sprintf(`{"recipe":"https://example.com/mcp/%s","target":"unreviewed"}`, rand.Text())
	c, run := connectorRunClient(t, f, without.Digest)
	if _, err := invokeConnectorTool(t, c, run, without.Digest, "connectors_begin", unreviewed); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("ordinary binding grant could stage a fresh recipe: %v", err)
	}
	testkit.Deny(t, "cap.connectors.review", true)
	granted := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.review"]},"config":{"approvals":{"mode":"auto"}}}`)
	assertCatalogEntryStaysPending(t, f, unreviewed)
	approvePublicClock(t, f, url, granted.Digest)
	checkConnectorProjection(t, f, granted.Digest, projected, true)
	f.script("tokyo-time", []workspaceCheck{{projected, `{"timezone":"Asia/Tokyo"}`, "+09:00"}})
	approveConnectorRestart(f, "publicclock")
	f.script("time-after-restart", []workspaceCheck{{projected, `{"timezone":"UTC"}`, "+00:00"}})
	deleteConnectorAndVerifyZero(t, f, granted.Digest, "publicclock", projected)
	approvePublicClock(t, f, "ghcr.io/stacklok/dockyard/uvx/mcp-server-time:2026.11.18", granted.Digest)
	f.script("time-from-image", []workspaceCheck{{projected, `{"timezone":"Asia/Tokyo"}`, "+09:00"}})
}

func assertCatalogEntryStaysPending(t *testing.T, f *workspaceProof, arguments string) {
	t.Helper()
	f.script("fresh-catalog-entry", []workspaceCheck{{"connectors_begin", arguments, `"state":"pending"`}})
	var published int
	err := AdminDB(t, "tool_hub").QueryRowContext(t.Context(),
		"SELECT count(*) FROM connector_slots WHERE owner=$1 AND space=$2", f.scope.Owner, f.scope.Space).Scan(&published)
	testkit.Deny(t, "adr.connector-catalog.review-required", err == nil && published == 0)
}

func TestDockerCatalogConnectsInSameConversation(t *testing.T) {
	t.Parallel()
	f := newWorkspaceProof(t, "docker-catalog-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["probe","ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.review"]}}`)
	active := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.review"]},"config":{"approvals":{"mode":"ask"}}}`)
	const projected = "conn_dockerthought_sequentialthinking"
	call := workspaceCall{"connectors_begin", `{"recipe":"https://hub.docker.com/mcp/server/sequentialthinking/overview","target":"dockerthought"}`}
	input := f.load("docker-catalog-begin", []workspaceStep{{Calls: []workspaceCall{call}},
		{ToolResult: `"state":"pending"`, Respond: "review pending"}})
	f.inject("docker-catalog-begin", input, 0)
	f.wait("sequentialthinking")
	checkConnectorProjection(t, f, active.Digest, projected, false)
	f.inject("docker-catalog-approved", "1", f.cursor)
	f.wait("Connector connected. Its tools are available")
	f.script("docker-catalog-call", []workspaceCheck{{projected,
		`{"thought":"Read the Docker catalog proof","thoughtNumber":1,"totalThoughts":1,"nextThoughtNeeded":false}`, "thoughtHistoryLength"}})
}

func approvePublicClock(t *testing.T, f *workspaceProof, source, digest string) {
	t.Helper()
	mark := "catalog-clock"
	if !strings.HasPrefix(source, "https://") {
		mark = "oci-clock"
	}
	args := fmt.Sprintf(`{"recipe":%q,"target":"publicclock"}`, source)
	call := workspaceCall{"connectors_begin", args}
	input := f.load(mark, []workspaceStep{
		{Calls: []workspaceCall{call}},
		{ToolResult: `"state":"pending"`, Respond: "review pending"},
	})
	f.inject(mark, input, 0)
	f.wait("toolhive:io.github.stacklok/time@1.0.0?")
	checkConnectorProjection(t, f, digest, "conn_publicclock_get_current_time", false)
	f.inject(mark+"-approved", "1", f.cursor)
	f.wait("Connector connected. Its tools are available")
}
