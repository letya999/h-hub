package svc

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const localFixtureURL = "https://metrics.mcp.hhub.invalid/mcp"

func TestLocalMCPUsesReviewedSocket(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.local-mcp-endpoints.exact-socket")
	peers, err := ReviewedLocalMCP("metrics,analytics")
	if err != nil || peers[localFixtureURL] != filepath.Join(localMCPDir, "metrics", "mcp.sock") {
		t.Fatalf("local peer config: %v %v", peers, err)
	}
	peers[localFixtureURL] = serveLocalFixture(t)
	c := Credentials{Local: peers}
	entry, err := c.readCatalog(t.Context(), ev1.CatalogReq{URL: localFixtureURL})
	if err != nil || entry.RemoteURL != localFixtureURL {
		t.Fatalf("approved local entry: %+v %v", entry, err)
	}
	probe, err := c.remoteMCP(t.Context(), ev1.RemoteReq{URL: entry.RemoteURL})
	if err != nil || len(probe.Schemas) != 1 || probe.Schemas["read_marker"] == nil {
		t.Fatalf("approved local inventory: %+v %v", probe, err)
	}
	call := ev1.RemoteReq{URL: entry.RemoteURL, Inventory: probe.Inventory, Tool: "read_marker", Arguments: json.RawMessage(`{"label":"fixture"}`)}
	result, err := c.remoteMCP(t.Context(), call)
	if err != nil || !containsMarker(result.Result) {
		t.Fatalf("approved local tool call: %s %v", result.Result, err)
	}
	call.URL = "https://unknown.mcp.hhub.invalid/mcp"
	_, err = c.remoteMCP(t.Context(), call)
	testkit.Deny(t, "adr.local-mcp-endpoints.exact-socket", herrors.CodeOf(err) == herrors.CodeForbidden)
}

func containsMarker(raw json.RawMessage) bool {
	var result struct{ StructuredContent struct{ Marker string } }
	return json.Unmarshal(raw, &result) == nil && result.StructuredContent.Marker == "socket fixture"
}

func serveLocalFixture(t *testing.T) string {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	type query struct {
		Label string `json:"label"`
	}
	type reply struct {
		Marker string `json:"marker"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "read_marker"},
		func(_ context.Context, _ *mcp.CallToolRequest, q query) (*mcp.CallToolResult, reply, error) {
			return nil, reply{Marker: "socket " + q.Label}, nil
		})
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true}))
	return serveLocalHTTP(t, mux)
}

func serveLocalHTTP(t *testing.T, handler http.Handler) string {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "mcp.sock")
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	httpServer := &http.Server{Handler: handler, ReadHeaderTimeout: time.Second}
	done := make(chan error, 1)
	go func() { done <- httpServer.Serve(listener) }()
	t.Cleanup(func() {
		if err := httpServer.Close(); err != nil {
			t.Error(err)
		}
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Error(err)
		}
	})
	return socket
}
