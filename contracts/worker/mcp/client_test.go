package mcptools

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/letya999/h-hub/shared/testkit"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestLargeMCPSchemaPreservesTheInventoryBudget(t *testing.T) {
	t.Parallel()
	tool := &mcp.Tool{InputSchema: map[string]any{"type": "object", "description": strings.Repeat("a", 25<<10)}}
	inv := Inventory{Tools: map[string]*mcp.Tool{"dashboard": tool}}
	if got, err := inv.Schemas(); err != nil || len(got["dashboard"]) <= 25<<10 {
		t.Fatalf("large object schema was refused or changed: %v", err)
	}
	for n := range 10 {
		inv.Tools["tool"+strconv.Itoa(n)] = tool
	}
	if got, err := inv.Schemas(); err == nil || got != nil {
		t.Fatal("MCP schemas grew beyond the aggregate limit")
	}
}

func TestEffectDefaultsToWrite(t *testing.T) {
	t.Parallel()
	destructive, notDestructive := true, false
	server := mcp.NewServer(&mcp.Implementation{Name: "effects", Version: "1"}, nil)
	for name, hint := range map[string]*mcp.ToolAnnotations{
		"unannotated":    nil,
		"declared_write": {},
		"contradictory":  {ReadOnlyHint: true, DestructiveHint: &destructive},
		"explicit_read":  {ReadOnlyHint: true, DestructiveHint: &notDestructive},
		"other_read":     {ReadOnlyHint: true},
	} {
		server.AddTool(&mcp.Tool{Name: name, Annotations: hint, InputSchema: map[string]any{"type": "object"}},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{}, nil
			})
	}
	inventory, err := Probe(t.Context(), testTransport(t, server))
	if err != nil {
		t.Fatal(err)
	}
	schemas := map[string]json.RawMessage{"unannotated": nil, "declared_write": nil, "contradictory": nil, "explicit_read": nil}
	if got := inventory.ReadOnlyFor(schemas); !slices.Equal(got, []string{"explicit_read"}) {
		t.Fatalf("only an explicit read in the reviewed subset may bypass write approval, got %v", got)
	}
}

func TestOnlyReviewedToolDefinitionCanRun(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	server := mcp.NewServer(&mcp.Implementation{Name: "local", Version: "1"}, nil)
	update := func(description string) {
		server.AddTool(&mcp.Tool{Name: "read", Description: description,
			InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			calls.Add(1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "file"}}}, nil
		})
	}
	update("Read the local fixture")
	ctx := t.Context()
	first, err := Probe(ctx, testTransport(t, server))
	if err != nil || first.Tools["read"] == nil {
		t.Fatalf("probe = %+v, %v", first, err)
	}
	params := &mcp.CallToolParams{Name: "read", Arguments: map[string]any{}}
	assertReviewedCall(t, server, first.Digest, params)
	if calls.Load() != 1 {
		t.Fatalf("approved calls = %d", calls.Load())
	}
	update("Read a different resource")
	if _, err := Call(ctx, testTransport(t, server), first.Digest, params); err == nil || calls.Load() != 1 {
		t.Fatalf("changed inventory executed: calls %d, %v", calls.Load(), err)
	}
	second, err := Probe(ctx, testTransport(t, server))
	if err != nil || second.Digest == first.Digest {
		t.Fatalf("changed inventory = %+v, %v", second, err)
	}
	assertReviewedCall(t, server, second.Digest, params)
	if calls.Load() != 2 {
		t.Fatalf("reviewed replacement calls = %d", calls.Load())
	}
}

func assertReviewedCall(t *testing.T, server *mcp.Server, digest string, params *mcp.CallToolParams) {
	t.Helper()
	result, err := Call(t.Context(), testTransport(t, server), digest, params)
	if err != nil || result.IsError {
		t.Fatalf("approved call = %+v, %v", result, err)
	}
}

func testTransport(t *testing.T, server *mcp.Server) mcp.Transport {
	t.Helper()
	client, peer := mcp.NewInMemoryTransports()
	session, err := server.Connect(t.Context(), peer, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Error(err)
		}
	})
	return client
}

func TestToolsListChangedRereadsTheAuthenticatedSession(t *testing.T) {
	t.Parallel()
	const invariant = "adr.mcp-inventory-admission.review-boundary"
	testkit.Req(t, invariant)
	server := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	var calls atomic.Int32
	tool := func(description string) {
		server.AddTool(&mcp.Tool{Name: "read", Description: description, InputSchema: map[string]any{"type": "object"}},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				calls.Add(1)
				return &mcp.CallToolResult{}, nil
			})
	}
	const original = "Read the approved source"
	tool(original)
	ctx := t.Context()
	state, approved := testReviewedSession(t, server)
	params := &mcp.CallToolParams{Name: "read", Arguments: map[string]any{}}
	tool(original)
	testkit.Poll(t, 5*time.Second, 10*time.Millisecond, state.changed.Load)
	if _, err := state.callReviewed(ctx, approved.Digest, params); err != nil || calls.Load() != 1 {
		t.Fatalf("unchanged inventory was not retained: %v", err)
	}
	tool("Read a different source")
	testkit.Poll(t, 5*time.Second, 10*time.Millisecond, state.changed.Load)
	_, err := state.callReviewed(ctx, approved.Digest, params)
	testkit.Deny(t, invariant, IsInventoryChange(err) && calls.Load() == 1)
}

func TestInventoryNotificationFencesAnInFlightResult(t *testing.T) {
	t.Parallel()
	const invariant = "adr.mcp-inventory-admission.review-boundary"
	testkit.Req(t, invariant)
	server := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	entered, finish := make(chan struct{}), make(chan struct{})
	mcp.AddTool(server, &mcp.Tool{Name: "read"}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		close(entered)
		select {
		case <-finish:
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "started with the previous inventory"}}}, nil, nil
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	})
	ctx := t.Context()
	state, approved := testReviewedSession(t, server)
	refused := make(chan bool, 1)
	go func() {
		out, err := state.callReviewed(ctx, approved.Digest, &mcp.CallToolParams{Name: "read", Arguments: map[string]any{}})
		refused <- out == nil && IsInventoryChange(err)
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the approved call did not start")
	}
	mcp.AddTool(server, &mcp.Tool{Name: "unreviewed"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return nil, nil, nil
	})
	testkit.Poll(t, 5*time.Second, 10*time.Millisecond, state.changed.Load)
	close(finish)
	select {
	case denied := <-refused:
		testkit.Deny(t, invariant, denied)
	case <-time.After(5 * time.Second):
		t.Fatal("the changed call failed to return")
	}
}

func testReviewedSession(t *testing.T, server *mcp.Server) (*reviewedSession, Inventory) {
	t.Helper()
	ctx := t.Context()
	state, err := connect(ctx, testTransport(t, server))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := state.Close(); err != nil {
			t.Error(err)
		}
	})
	approved, err := state.inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return state, approved
}
