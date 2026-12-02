package mcptools

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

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
