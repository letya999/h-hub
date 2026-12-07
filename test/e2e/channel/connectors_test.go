//go:build hhube2e

package channel

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
	"github.com/letya999/h-hub/test/reference"
)

func TestConnectorLifecycle(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "cap.connectors.manage")
	f := newWorkspaceProof(t, "connectors_"+Nonce)
	secret := installCLITestSecret(t)
	without := f.activate("user", `{"grants":{"allow":["tools.use"]},"config":{"approvals":{"mode":"ask"}}}`)
	checkConnectorProjection(t, f, without.Digest, "connectors_search", false)
	f.denyCall(without.Digest, "connectors", "connectors_search", "cap.connectors.manage")
	f.activate("platform", `{"tools":{"core":["probe","ownerreq","connectors","skills"]},"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review","gitlab.read","skills.read"]}}`)
	activation := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review","gitlab.read","skills.read"]},"config":{"approvals":{"mode":"ask"}},"tools":{"connectors":["clock","gitlab","broken"]}}`)
	digest := activation.Digest
	requireConnectorRefusal(f, digest, "connectors_begin",
		fmt.Sprintf(`{"recipe":%q,"target":"unapproved"}`, "toolhive:io.github.stacklok/time@unreviewed-"+Nonce), herrors.CodeNotFound)
	imported := importReferenceRecipe(t, "reference-time")
	repeated := importReferenceRecipe(t, "reference-time")
	if !reflect.DeepEqual(imported, repeated) || imported.Digest == "" {
		t.Fatalf("recipe import is not deterministic: %+v vs %+v", imported, repeated)
	}
	timeRecipe := imported.Ref()
	gitlab := importReferenceRecipe(t, "local-gitlab")
	if !slices.Contains(gitlab.CredentialFieldIDs(), "GITLAB_TOKEN") || len(gitlab.Network.Hosts) != 0 {
		t.Fatalf("credential-check recipe carries network hosts or misses its field: %+v", gitlab)
	}
	proveConnectorSearchAndSkill(f)
	assertImportedRecipeSearch(t, f, digest, timeRecipe)
	approveConnector(f, "time", timeRecipe, "clock")
	targetTool := "conn_clock_get_current_time"
	checkConnectorProjection(t, f, digest, targetTool, true)
	f.script("conncall", []workspaceCheck{{targetTool, `{"timezone":"UTC"}`, "+00:00"}})
	approveConnectorRestart(f, "clock")
	f.script("conncall-after-restart", []workspaceCheck{{targetTool, `{"timezone":"Asia/Tokyo"}`, "+09:00"}})
	assertConnectorCallReplay(t, f, digest, targetTool)
	f.chat("slash-connectors", "/connectors", "clock — live")
	requireConnectorRefusal(f, digest, "connectors_begin", fmt.Sprintf(`{"recipe":%q,"target":"clock"}`, gitlab.Ref()), herrors.CodeConflict)
	requireConnectorRefusal(f, digest, "connectors_begin", `{"recipe":"toolhive:invalid recipe@1","target":"remotehub"}`, herrors.CodeInvalid)
	assertCLICredentialConnector(t, f, digest, gitlab.Ref(), secret)
	assertFailedProbeLeavesNoActiveConnector(t, f, digest, timeRecipe)
	digest = verifyConnectorSelection(t, f, targetTool)
	deleteConnectorAndVerifyZero(t, f, digest, "clock", targetTool)
	checkReferenceHermesTools(t, f, "deleted-clock-hidden", targetTool, false)
}

func verifyConnectorSelection(t *testing.T, f *workspaceProof, tool string) string {
	t.Helper()
	hidden := f.activate("user", `{"tools":{"connectors":[]}}`).Digest
	checkConnectorProjection(t, f, hidden, tool, false)
	c, run := probeClient(t, f, hidden)
	if _, err := invokeConnectorTool(t, c, run, hidden, tool, `{"timezone":"UTC"}`); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("unselected connector call: %v", err)
	}
	f.chat("hidden-connector-list", "/connectors", "clock — live")
	visible := f.activate("user", `{"tools":{"connectors":["clock"]}}`).Digest
	checkConnectorProjection(t, f, visible, tool, true)
	checkConnectorProjection(t, f, visible, "conn_gitlab_gitlab_credential_check", false)
	f.script("clock-selected-again", []workspaceCheck{{tool, `{"timezone":"UTC"}`, "+00:00"}})
	return visible
}

// importReferenceRecipe installs an acceptance recipe as an artifact through
// the service API, the way any operator gets one: the platform ships none.
func importReferenceRecipe(t *testing.T, name string) thv1.Recipe {
	t.Helper()
	recipe, ok := reference.Recipes()[name]
	if !ok {
		t.Fatalf("no acceptance recipe named %q", name)
	}
	res, err := operatorPackageClient(t).RecipeImport(t.Context(),
		thv1.RecipeImportReq{Artifact: &thv1.RecipeArtifact{Recipe: recipe}})
	if err != nil {
		t.Fatalf("import acceptance recipe %s: %v", name, err)
	}
	return res.Recipe
}

func approveConnector(f *workspaceProof, mark, recipe, target string) {
	f.t.Helper()
	args := fmt.Sprintf(`{"recipe":%q,"target":%q}`, recipe, target)
	call := workspaceCall{"connectors_begin", args}
	input := f.load(mark, []workspaceStep{
		{Calls: []workspaceCall{call}},
		{ToolResult: `"state":"pending"`, Respond: "waiting for " + mark},
	})
	f.inject(mark, input, 0)
	f.wait("Connect local target " + target)
	f.inject(mark+"-yes", "1", f.cursor)
	f.wait("Installing " + target + " — connected")
}

func approveConnectorRestart(f *workspaceProof, target string) {
	f.t.Helper()
	call := workspaceCall{"connectors_edit", fmt.Sprintf(`{"target":%q,"action":"restart"}`, target)}
	input := f.load("restart-connector", []workspaceStep{
		{Calls: []workspaceCall{call}},
		{ToolResult: `"state":"pending"`, Respond: "waiting for restart approval"},
	})
	f.inject("restart-connector", input, 0)
	f.wait("Restart " + target + " with the existing recipe")
	f.inject("restart-connector-yes", "1", f.cursor)
	f.wait("Connector checked and restarted.")
}

func requireConnectorRefusal(f *workspaceProof, digest, tool, args string, want herrors.Code) {
	f.t.Helper()
	c, run := probeClient(f.t, f, digest)
	if _, err := invokeConnectorTool(f.t, c, run, digest, tool, args); herrors.CodeOf(err) != want {
		f.t.Fatalf("%s for %s: want %s, got %v", tool, args, want, err)
	}
}

func proveConnectorSearchAndSkill(f *workspaceProof) {
	f.t.Helper()
	call := workspaceCall{"connectors_search", `{"query":"server-time"}`}
	input := f.load("connsearch", []workspaceStep{
		{SystemHas: []string{"hhub-connectors"}, Calls: []workspaceCall{{"skills_read", `{"name":"hhub-connectors"}`}}},
		{ToolResult: "connectors_search", Calls: []workspaceCall{call}},
		{ToolResult: "server-time", Respond: "recipe search complete"},
	})
	f.chat("connsearch", input, "recipe search complete")
}

func assertImportedRecipeSearch(t *testing.T, f *workspaceProof, digest, ref string) {
	t.Helper()
	c, run := probeClient(t, f, digest)
	raw, err := invokeConnectorTool(t, c, run, digest, "connectors_search", `{"query":""}`)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Results []struct{ Recipe thv1.Recipe }
		Catalog json.RawMessage
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Catalog) != 0 {
		t.Fatal("an empty query searched external catalogs")
	}
	if !slices.ContainsFunc(out.Results, func(hit struct{ Recipe thv1.Recipe }) bool { return hit.Recipe.Ref() == ref }) {
		t.Fatalf("connector search omitted the imported recipe %s", ref)
	}
}

func invokeConnectorTool(t *testing.T, c thv1.Client, run, digest, tool, args string) (json.RawMessage, error) {
	t.Helper()
	res, err := c.Invoke(t.Context(), thv1.InvokeReq{Run: run, Digest: digest, Toolset: "connectors", Tool: tool,
		Arguments: json.RawMessage(args), Key: rand.Text()})
	if err != nil {
		return nil, err
	}
	return res.Result, nil
}

func assertConnectorCallReplay(t *testing.T, f *workspaceProof, digest, tool string) {
	t.Helper()
	c, run := probeClient(t, f, digest)
	req := thv1.InvokeReq{Run: run, Digest: digest, Toolset: "connectors", Tool: tool,
		Arguments: json.RawMessage(`{"timezone":"UTC"}`), Key: rand.Text()}
	first, err := c.Invoke(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := c.Invoke(t.Context(), req)
	var firstValue, replayValue any
	if err != nil || json.Unmarshal(first.Result, &firstValue) != nil || json.Unmarshal(replay.Result, &replayValue) != nil ||
		!reflect.DeepEqual(firstValue, replayValue) {
		t.Fatalf("connector call replay: got %s, want %s (%v)", replay.Result, first.Result, err)
	}
	req.Arguments = json.RawMessage(`{"timezone":"Europe/Moscow"}`)
	if _, err := c.Invoke(t.Context(), req); herrors.CodeOf(err) != herrors.CodeConflict {
		t.Fatalf("connector call key with changed arguments: %v", err)
	}
}

func checkConnectorProjection(t *testing.T, f *workspaceProof, digest, tool string, want bool) {
	t.Helper()
	c, run := probeClient(t, f, digest)
	p, err := c.Projection(t.Context(), thv1.ProjectionReq{Run: run, Digest: digest})
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, definition := range p.Core {
		if definition.Name == tool {
			if tool == "conn_clock_get_current_time" {
				var schema struct {
					Properties map[string]json.RawMessage `json:"properties"`
					Required   []string                   `json:"required"`
				}
				if err := json.Unmarshal(definition.Parameters, &schema); err != nil || len(schema.Properties["timezone"]) == 0 ||
					!slices.Contains(schema.Required, "timezone") {
					t.Fatalf("clock tool does not expose its required timezone: %s", definition.Parameters)
				}
			}
			seen = true
		}
	}
	if seen != want {
		t.Fatalf("connector projection %s: got %v want %v; core=%+v", tool, seen, want, p.Core)
	}
}

func assertCLICredentialConnector(t *testing.T, f *workspaceProof, digest, recipe, secret string) {
	t.Helper()
	approveConnector(f, "cli", recipe, "gitlab")
	c, run := probeClient(t, f, digest)
	raw, err := invokeConnectorTool(t, c, run, digest, "conn_gitlab_gitlab_credential_check", `{}`)
	if err != nil || !bytes.Contains(raw, []byte(`"exit_code":0`)) {
		t.Fatalf("CLI connector credential call: %s %v", raw, err)
	}
	if bytes.Contains(raw, []byte(secret)) {
		t.Fatal("CLI credential value appeared in connector output")
	}
}

func installBrokenConnectorRecipe(t *testing.T) thv1.Recipe {
	t.Helper()
	base := importReferenceRecipe(t, "reference-time")
	base.Name += "-broken-probe-" + strings.ToLower(Nonce)
	base.Version = "broken"
	base.Launch.Argv = []string{"/bin/sh"}
	base.Digest = base.ContentDigest()
	// The recipe enters through the service so it gets a lifecycle row like
	// any other; writing the catalog table directly would leave it stateless.
	res, err := operatorPackageClient(t).RecipeImport(t.Context(),
		thv1.RecipeImportReq{Artifact: &thv1.RecipeArtifact{Recipe: base}})
	if err != nil {
		t.Fatalf("install broken probe recipe: %v", err)
	}
	return res.Recipe
}

func assertFailedProbeLeavesNoActiveConnector(t *testing.T, f *workspaceProof, digest, replacement string) {
	t.Helper()
	bad := installBrokenConnectorRecipe(t)
	key := bad.Registry + ":" + bad.Name + "@" + bad.Version
	args := fmt.Sprintf(`{"recipe":%q,"target":"broken"}`, key)
	call := workspaceCall{"connectors_begin", args}
	input := f.load("brokenprobe", []workspaceStep{
		{Calls: []workspaceCall{call}},
		{ToolResult: `"state":"pending"`, Respond: "waiting for broken probe"},
	})
	f.inject("brokenprobe", input, 0)
	f.wait("Connect local target broken")
	f.inject("brokenprobe-yes", "1", f.cursor)
	db := AdminDB(t, "tool_hub")
	failed := awaitBrokenAttempt(t, db, f, 0)
	checkConnectorProjection(t, f, digest, "conn_broken_get_current_time", false)
	c, run := probeClient(t, f, digest)
	_, err := invokeConnectorTool(t, c, run, digest, "connectors_begin",
		fmt.Sprintf(`{"recipe":%q,"target":"broken"}`, replacement))
	if herrors.CodeOf(err) != herrors.CodeConflict {
		t.Fatalf("retryable probe failure did not keep the target slot: %v", err)
	}
	approveConnectorRetry(f, "broken")
	if retried := awaitBrokenAttempt(t, db, f, failed); retried == failed {
		t.Fatal("connector retry reused the failed attempt")
	}
	deleteConnectorAndVerifyZero(t, f, digest, "broken", "conn_broken_get_current_time")
}

func awaitBrokenAttempt(t *testing.T, db *sql.DB, f *workspaceProof, after int64) int64 {
	t.Helper()
	var id, found int64
	testkit.Poll(t, 150*time.Second, 250*time.Millisecond, func() bool {
		var state string
		err := db.QueryRowContext(t.Context(), `SELECT a.id,m.state FROM connector_attempts a
			JOIN connectors c ON c.id=a.connector JOIN fsm.machines m ON m.kind='connector-attempt' AND m.id=a.id::text
			WHERE c.target='broken' AND c.owner=$1 AND c.space=$2 ORDER BY a.id DESC LIMIT 1`,
			f.scope.Owner, f.scope.Space).Scan(&id, &state)
		if err == nil && id != after && state == "failed" {
			found = id
			return true
		}
		return false
	})
	return found
}

func approveConnectorRetry(f *workspaceProof, target string) {
	f.t.Helper()
	call := workspaceCall{"connectors_edit", fmt.Sprintf(`{"target":%q,"action":"retry"}`, target)}
	input := f.load("retry-connector-"+target, []workspaceStep{
		{Calls: []workspaceCall{call}},
		{ToolResult: `"state":"pending"`, Respond: "waiting for retry approval"},
	})
	f.inject("retry-connector-"+target, input, 0)
	f.wait("Retry the failed step for " + target + "?")
	f.inject("retry-connector-yes", "1", f.cursor)
	f.wait("The failed step will resume with the approved recipe.")
}

func approveConnectorDeletion(f *workspaceProof, target string) {
	f.t.Helper()
	args := fmt.Sprintf(`{"target":%q}`, target)
	call := workspaceCall{"connectors_delete", args}
	input := f.load("delete"+target, []workspaceStep{
		{Calls: []workspaceCall{call}},
		{ToolResult: `"durable":true`, Respond: "waiting for delete approval"},
	})
	f.inject("delete"+target, input, 0)
	f.wait("Delete connector target " + target)
	f.inject("delete"+target+"-yes", "1", f.cursor)
	f.wait("Calls to the selected connectors are disabled.")
}

func TestConnectorBatchRemoval(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "cap.connectors.manage")
	f := newWorkspaceProof(t, "batch_remove_"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]}}`)
	digest := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]},"config":{"approvals":{"mode":"auto"}},"tools":{"connectors":["clock-a","clock-b","clock-c","clock-d","clock-e","clock-f","clock-solo"]}}`).Digest
	ref := importReferenceRecipe(t, "reference-time").Ref()
	names := []string{"clock-a", "clock-b", "clock-c", "clock-d", "clock-e", "clock-f"}
	for _, name := range names {
		approveConnector(f, name, ref, name)
	}
	var calls []workspaceCall
	for _, name := range names {
		calls = append(calls, workspaceCall{"connectors_delete", fmt.Sprintf(`{"target":%q}`, name)})
	}
	batch := f.load("batch-remove", []workspaceStep{
		{Calls: []workspaceCall{{"conn_clock-a_get_current_time", `{"timezone":"UTC"}`}}},
		{ToolResult: "+00:00", Calls: calls[:3]},
		{ToolResult: `"durable":true`, Calls: append(calls[3:], calls[0])},
		{ToolResult: `"durable":true`, Respond: "Look for a modal outside this chat."},
	})
	after := f.cursor
	f.inject("batch-remove", batch, 0)
	prompt := "Delete these connectors and remove their local resources?\n\n" + strings.Join(names, ", ")
	f.wait(prompt)
	outbox, err := MockClient(t, f.scope.Owner, "ReadOutbox").ReadOutbox(t.Context(), cv1.ReadOutboxReq{
		External: f.scope.Owner, After: after,
	})
	confirmations := slices.DeleteFunc(outbox.Messages, func(message cv1.OutMessage) bool { return message.Kind != "request" })
	if err != nil || len(confirmations) != 1 || confirmations[0].Body != prompt+"\n1. yes\n2. no" {
		t.Fatalf("expected one authoritative confirmation, got %+v (%v)", confirmations, err)
	}
	f.inject("batch-remove-yes", "1", confirmations[0].Seq)
	f.wait("Cleanup verified for 0 of 6")
	f.wait("Removed: " + strings.Join(names, ", "))
	history := f.load("batch-history", []workspaceStep{
		{Calls: []workspaceCall{{"connectors_list", `{"include_history":true}`}}},
		{ToolResult: `"receipt":true`, Respond: "verified removal history"},
	})
	f.inject("batch-history", history, 0)
	f.wait("verified removal history")
	db := AdminDB(t, "tool_hub")
	var approvals, receipts int
	err = db.QueryRowContext(t.Context(), `SELECT
		(SELECT count(*) FROM owner_requests WHERE owner=$1 AND space=$2 AND starts_with(action_key,'durable/delete-connector/')),
		(SELECT count(*) FROM connector_zero_receipts r JOIN connectors c ON c.id=r.connector WHERE c.owner=$1 AND c.space=$2)`,
		f.scope.Owner, f.scope.Space).Scan(&approvals, &receipts)
	if err != nil || approvals != 1 || receipts != len(names) {
		t.Fatalf("batch approvals=%d receipts=%d err=%v", approvals, receipts, err)
	}
	approveConnector(f, "single-clock", ref, "clock-solo")
	deleteConnectorAndVerifyZero(t, f, digest, "clock-solo", "conn_clock-solo_get_current_time")
}

func deleteConnectorAndVerifyZero(t *testing.T, f *workspaceProof, digest, target, targetTool string) {
	t.Helper()
	after := f.cursor
	approveConnectorDeletion(f, target)
	checkConnectorProjection(t, f, digest, targetTool, false)
	requireConnectorRefusal(f, digest, targetTool, `{"timezone":"UTC"}`, herrors.CodeForbidden)
	f.cursor = max(f.cursor, WaitMock(t, f.scope.Owner, after, "Removed: "+target, 30*time.Second))
	owner := &thv1.Client{T: thv1.HTTP{C: httpapi.NewClient(ToolURL, OwnerToken(t, f.scope, "tool-hub"))}}
	testkit.Poll(t, 30*time.Second, 250*time.Millisecond, func() bool {
		res, err := owner.ListConnectors(context.Background(), thv1.ListConnectorsReq{IncludeHistory: true})
		if err != nil {
			return false
		}
		for _, item := range res.Connectors {
			if item.Target == target {
				return item.State == "gone" && item.Receipt
			}
		}
		return false
	})
	var receipt string
	if err := AdminDB(t, "tool_hub").QueryRowContext(context.Background(), `SELECT payload::text FROM connector_zero_receipts r
		JOIN connectors c ON c.id=r.connector WHERE c.target=$1 AND c.owner=$2 AND c.space=$3`,
		target, f.scope.Owner, f.scope.Space).Scan(&receipt); err != nil {
		t.Fatal(err)
	}
	var zero struct {
		ResourcesZero bool `json:"resources_zero"`
	}
	if json.Unmarshal([]byte(receipt), &zero) != nil || !zero.ResourcesZero || strings.Contains(receipt, cliTestSecretPrefix+Nonce) {
		t.Fatalf("bad zero receipt: %s", receipt)
	}
}
