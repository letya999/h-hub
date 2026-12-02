//go:build hhube2e

package channel

import (
	"fmt"
	"strings"
	"testing"

	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestCatalogLinkConnectsInSameConversation(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "cap.connectors.review")
	f := newWorkspaceProof(t, "catalog-link-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["probe","ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.review"]}}`)
	without := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage"]},"config":{"approvals":{"mode":"auto"}}}`)
	const url = "https://github.com/stacklok/toolhive-catalog/tree/main/registries/toolhive/servers/time"
	const projected = "conn_publicclock_get_current_time"
	args := fmt.Sprintf(`{"recipe":%q,"target":"publicclock"}`, url)
	checkConnectorProjection(t, f, without.Digest, projected, false)
	var installed bool
	if err := AdminDB(t, "tool_hub").QueryRowContext(t.Context(), `SELECT EXISTS(SELECT 1 FROM recipe_catalog
		WHERE registry='toolhive' AND name='io.github.stacklok/time' AND version='1.0.0')`).Scan(&installed); err != nil {
		t.Fatal(err)
	}
	if !installed {
		c, token := connectorRunClient(t, f, without.Digest)
		if _, err := invokeConnectorTool(t, c, token, without.Digest, "connectors_begin", args); herrors.CodeOf(err) != herrors.CodeForbidden {
			t.Fatalf("ordinary binding grant could stage a fresh recipe: %v", err)
		}
		testkit.Deny(t, "cap.connectors.review", true)
	}
	granted := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.review"]},"config":{"approvals":{"mode":"auto"}}}`)
	approvePublicClock(t, f, url, granted.Digest, installed)
	checkConnectorProjection(t, f, granted.Digest, projected, true)
	f.script("tokyo-time", []workspaceCheck{{projected, `{"timezone":"Asia/Tokyo"}`, "+09:00"}})
	approveConnectorRestart(f, "publicclock")
	f.script("time-after-restart", []workspaceCheck{{projected, `{"timezone":"UTC"}`, "+00:00"}})
	deleteConnectorAndVerifyZero(t, f, granted.Digest, "publicclock", projected)
	approvePublicClock(t, f, "ghcr.io/stacklok/dockyard/uvx/mcp-server-time:2026.11.18", granted.Digest, true)
	f.script("time-from-image", []workspaceCheck{{projected, `{"timezone":"Asia/Tokyo"}`, "+09:00"}})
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

func approvePublicClock(t *testing.T, f *workspaceProof, source, digest string, installed bool) {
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
	prompt := "Image: ghcr.io/stacklok/dockyard/uvx/mcp-server-time@sha256:"
	if installed {
		prompt = "Connect local target publicclock with reviewed recipe toolhive:io.github.stacklok/time@1.0.0?"
	}
	f.wait(prompt)
	checkConnectorProjection(t, f, digest, "conn_publicclock_get_current_time", false)
	f.inject(mark+"-approved", "1", f.cursor)
	f.wait("Connector connected. Its tools are available")
}
