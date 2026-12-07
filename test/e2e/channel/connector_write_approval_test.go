//go:build hhube2e

package channel

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestConnectorWriteWaitsForOneExactApproval(t *testing.T) {
	t.Parallel()
	const peer = "mcp-write-proof"
	const endpoint = "https://" + peer + ".mcp.hhub.invalid/mcp"
	const tool = "conn_writer_store_note"
	var calls atomic.Int32
	var note atomic.Value
	server := mcp.NewServer(&mcp.Implementation{Name: peer, Version: "1"}, nil)
	type arguments struct {
		Note string `json:"note"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "store_note"}, func(_ context.Context, _ *mcp.CallToolRequest, args arguments) (*mcp.CallToolResult, any, error) {
		note.Store(args.Note)
		if calls.Add(1) != 1 {
			return nil, nil, errors.New("duplicate connector write")
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "exact note stored"}}}, nil, nil
	})
	serveConnectorSocket(t, peer, mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	f, digest := onboardingOwner(t, peer+"-"+Nonce, `["writer"]`)
	reviewRemoteTools(t, f, digest, remoteFixture{endpoint, endpoint, "writer", tool})
	digest = f.activate("user", `{"config":{"approvals":{"mode":"auto"}},"tools":{"connectors":["writer"]}}`).Digest
	awaitMockFormTool(t, f, digest, tool)
	const args = `{"note":"left\u202eright"}`
	mark := "connector-write-" + Nonce
	input := f.load(mark, []workspaceStep{
		{Calls: []workspaceCall{{tool, args}}},
		{ToolResult: `"state":"pending"`, Respond: "waiting for this write approval"},
	})
	f.chat(mark, input, `"note":"left\u202eright"`)
	approval := f.cursor
	if calls.Load() != 0 {
		t.Fatal("the connector was invoked before the owner approved the proposal")
	}
	f.inject(mark+"-yes", "1", approval)
	testkit.Poll(t, 30*time.Second, 100*time.Millisecond, func() bool { return calls.Load() > 0 })
	if got := note.Load(); got != "left\u202eright" {
		t.Fatalf("connector received changed arguments: %q", got)
	}
	assertConnectorWriteReplay(t, f, digest, tool)
	f.inject(mark+"-repeat", "1", approval)
	f.wait("That request is already closed.")
	if calls.Load() != 1 {
		t.Fatalf("one approval invoked the connector %d times", calls.Load())
	}
}

func approveTestConnectorWrite(t *testing.T, f *workspaceProof, digest, actual string, check workspaceCheck) json.RawMessage {
	t.Helper()
	mark := f.scope.Owner + "-" + check.name + "-" + rand.Text()
	input := f.load(mark, []workspaceStep{
		{Calls: []workspaceCall{{check.name, check.args}}},
		{ToolResult: `"state":"pending"`, Respond: "waiting for one write"},
	})
	f.chat(mark, input, "Run "+actual+" once?")
	var job string
	if err := AdminDB(t, "task_engine").QueryRowContext(t.Context(),
		`SELECT id FROM jobs WHERE owner=$1 AND space=$2 AND input=$3`, f.scope.Owner, f.scope.Space, input).Scan(&job); err != nil {
		t.Fatal(err)
	}
	f.inject(mark+"-yes", "1", f.cursor)
	client, req := connectorWriteReplay(t, f, digest, check.name, job)
	if string(req.Arguments) != check.args {
		t.Fatalf("approved changed connector arguments: %s", req.Arguments)
	}
	db := AdminDB(t, "tool_hub")
	var raw json.RawMessage
	testkit.Poll(t, 30*time.Second, 100*time.Millisecond, func() bool {
		res, err := client.Invoke(t.Context(), req)
		raw = res.Result
		var outcome string
		seen := db.QueryRowContext(t.Context(), `SELECT action_result FROM owner_requests
			WHERE job=$1 AND starts_with(action_key,'durable/connector-write/')`, job).Scan(&outcome)
		return err == nil && !res.OwnerApproval && seen == nil && outcome == "channel.phase.done" &&
			strings.Contains(string(raw), check.result)
	})
	return raw
}

func assertConnectorWriteReplay(t *testing.T, f *workspaceProof, digest, tool string) {
	t.Helper()
	client, req := connectorWriteReplay(t, f, digest, tool, "")
	testkit.Poll(t, 10*time.Second, 100*time.Millisecond, func() bool {
		res, err := client.Invoke(t.Context(), req)
		return err == nil && !res.OwnerApproval && strings.Contains(string(res.Result), "exact note stored")
	})
	req.Arguments = json.RawMessage(`{"note":"changed valid arguments"}`)
	if _, err := client.Invoke(t.Context(), req); herrors.CodeOf(err) != herrors.CodeConflict {
		t.Fatalf("changed arguments reused the idempotency key: %v", err)
	}
	var approvals int
	if err := AdminDB(t, "tool_hub").QueryRowContext(t.Context(), `SELECT count(*) FROM owner_requests
		WHERE owner=$1 AND space=$2 AND starts_with(action_key,'durable/connector-write/')`,
		f.scope.Owner, f.scope.Space).Scan(&approvals); err != nil || approvals != 1 {
		t.Fatalf("changed arguments created another approval: count=%d, error=%v", approvals, err)
	}
}

func connectorWriteReplay(t *testing.T, f *workspaceProof, digest, tool, jobID string) (thv1.Client, thv1.InvokeReq) {
	t.Helper()
	var job, run, key, args string
	if err := AdminDB(t, "tool_hub").QueryRowContext(t.Context(), `SELECT job,run,review->>'Key',review->>'Args'
		FROM (
			SELECT job,run,substring(action_key from '{.*$')::jsonb AS review
			FROM owner_requests WHERE owner=$1 AND space=$2 AND starts_with(action_key,'durable/connector-write/')
		) AS approved WHERE review->>'Tool'=$3 AND ($4='' OR job=$4)`,
		f.scope.Owner, f.scope.Space, tool, jobID).Scan(&job, &run, &key, &args); err != nil {
		t.Fatal(err)
	}
	token := MintRunToken(t, f.scope, job, run, digest)
	client := thv1.Client{T: thv1.HTTP{C: httpapi.NewClient(ToolURL, token)}}
	return client, thv1.InvokeReq{Run: run, Digest: digest, Toolset: "connectors", Tool: tool, Key: key, Arguments: json.RawMessage(args)}
}
