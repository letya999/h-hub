//go:build hhube2e

package channel

import (
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/httpapi"
	. "github.com/letya999/h-hub/test/e2e/harness"
	"github.com/letya999/h-hub/test/reference"
)

func TestReferenceMCPConnectors(t *testing.T) {
	t.Parallel()
	servers, err := reference.MCP()
	if err != nil {
		t.Fatal(err)
	}
	f := newWorkspaceProof(t, "reference_mcp_"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use","workspace.read","workspace.write"]}}`)
	f.activate("platform", `{"tools":{"core":["connectors","ownerreq","files"]},"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review","workspace.read","workspace.write"]}}`)
	active := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review","workspace.read","workspace.write"]},"config":{"approvals":{"mode":"ask"}},"tools":{"connectors":["reference-clock","reference-files","reference-memory"]}}`)
	for _, server := range servers {
		_, ref, _ := strings.Cut(server.Recipe, ":")
		name, _, _ := strings.Cut(ref, "@")
		server.Recipe = importReferenceRecipe(t, name).Ref()
		approveConnector(f, server.Target, server.Recipe, server.Target)
		verifyReferenceConnector(t, f, server)
		checks := referenceToolChecks(server.Target)
		if len(checks) == 0 {
			t.Fatalf("no tool check for %s", server.Target)
		}
		checkReferenceHermesTools(t, f, "offered-"+server.Target, checks[0].name, true)
		if len(checks) > 1 {
			actual := strings.TrimPrefix(checks[0].name, "conn_"+server.Target+"_")
			approveTestConnectorWrite(t, f, active.Digest, actual, checks[0])
			f.script("verify-write-"+server.Target, checks[1:])
		} else {
			f.script("exercise-"+server.Target, checks)
		}
		deleteConnectorAndVerifyZero(t, f, active.Digest, server.Target, checks[0].name)
		checkReferenceHermesTools(t, f, "revoked-"+server.Target, checks[0].name, false)
	}
}

func checkReferenceHermesTools(t *testing.T, f *workspaceProof, mark, tool string, want bool) {
	t.Helper()
	after := f.cursor
	const prefix = "answer: tools ["
	f.chat(mark, "list my current tools", prefix)
	client := MockClient(t, f.scope.Owner, "ReadOutbox")
	out, err := client.ReadOutbox(t.Context(), cv1.ReadOutboxReq{External: f.scope.Owner, After: after})
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range out.Messages {
		if message.Seq == f.cursor && strings.HasPrefix(message.Body, prefix) {
			names := strings.Split(strings.TrimSuffix(strings.TrimPrefix(message.Body, prefix), "]"), ",")
			if slices.Contains(names, tool) != want {
				t.Fatalf("Hermes tools after %s: %s", mark, message.Body)
			}
			return
		}
	}
	t.Fatalf("Hermes did not report its offered tools after %s", mark)
}

func verifyReferenceConnector(t *testing.T, f *workspaceProof, server reference.MCPServer) {
	t.Helper()
	owner := &thv1.Client{T: thv1.HTTP{C: httpapi.NewClient(ToolURL, OwnerToken(t, f.scope, "tool-hub"))}}
	list, err := owner.ListConnectors(t.Context(), thv1.ListConnectorsReq{})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range list.Connectors {
		if item.Target != server.Target {
			continue
		}
		if item.State != "live" || item.Recipe != server.Recipe || item.Inventory != server.Inventory {
			t.Fatalf("unexpected active reference connector: %+v", item)
		}
		var id string
		err := AdminDB(t, "spawn_controller").QueryRowContext(t.Context(),
			"SELECT image_id FROM image_pins WHERE reference=$1", server.Image).Scan(&id)
		if err != nil || !strings.HasPrefix(id, "sha256:") {
			t.Fatalf("approved reference image %s was not installed: %v", server.Image, err)
		}
		return
	}
	t.Fatalf("reference connector %s missing", server.Target)
}

func referenceToolChecks(target string) []workspaceCheck {
	switch target {
	case "reference-clock":
		return []workspaceCheck{{"conn_reference-clock_get_current_time", `{"timezone":"UTC"}`, "+00:00"}}
	case "reference-files":
		marker := rand.Text()
		return []workspaceCheck{
			{"conn_reference-files_write_file", fmt.Sprintf(`{"path":"/workspace/files/reference-proof.txt","content":%q}`, marker), "reference-proof.txt"},
			{"files_read", `{"path":"files/reference-proof.txt"}`, marker},
		}
	case "reference-memory":
		entity := rand.Text()
		return []workspaceCheck{
			{"conn_reference-memory_create_entities", fmt.Sprintf(`{"entities":[{"name":%q,"entityType":"proof","observations":["persisted"]}]}`, entity), entity},
			{"files_read", `{"path":"files/reference-memory.jsonl"}`, entity},
		}
	default:
		return nil
	}
}
