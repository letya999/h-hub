// Package mcptools checks tool inventories on the authenticated MCP session used for a call.
package mcptools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Inventory contains the definitions reviewed together for a worker image.
type Inventory struct {
	Digest string
	Tools  map[string]*mcp.Tool
}

const maxReviewedTools = 32
const maxToolSchemaBytes = 32 << 10
const maxInventorySchemaBytes = maxReviewedTools * (8 << 10)

// Schemas is the bounded object-parameter surface eligible for projection.
func (i Inventory) Schemas() (map[string]json.RawMessage, error) {
	return i.SchemasFor(nil)
}

// SchemasFor projects the reviewed subset while the digest still covers the full inventory.
func (i Inventory) SchemasFor(reviewed map[string]string) (map[string]json.RawMessage, error) {
	tools := i.Tools
	if len(reviewed) > 0 {
		tools = make(map[string]*mcp.Tool, len(reviewed))
		for name := range reviewed {
			tool := i.Tools[name]
			if tool == nil {
				return nil, fmt.Errorf("declared connector tool %q missing", name)
			}
			tools[name] = tool
		}
	}
	if len(tools) > maxReviewedTools {
		return nil, errors.New("MCP connector tool count exceeds review limit")
	}
	out := make(map[string]json.RawMessage, len(tools))
	total := 0
	for name, tool := range tools {
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil || len(raw) > maxToolSchemaBytes || len(raw) == 0 || raw[0] != '{' {
			return nil, fmt.Errorf("invalid MCP tool schema for %q", name)
		}
		total += len(raw)
		if total > maxInventorySchemaBytes {
			return nil, errors.New("MCP connector schema inventory exceeds review limit")
		}
		out[name] = raw
	}
	return out, nil
}

// Probe initializes a fresh MCP session and reads every tools/list page.
func Probe(ctx context.Context, transport mcp.Transport) (Inventory, error) {
	session, err := connect(ctx, transport)
	if err != nil {
		return Inventory{}, err
	}
	inventory, err := list(ctx, session)
	return inventory, errors.Join(err, session.Close())
}

// Call checks the current inventory on the same session used for the call.
// The caller supplies the digest from the approved record after grant admission.
func Call(ctx context.Context, transport mcp.Transport, digest string, params *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	if params == nil || params.Name == "" || digest == "" {
		return nil, errors.New("missing approved tool or inventory")
	}
	session, err := connect(ctx, transport)
	if err != nil {
		return nil, err
	}
	result, err := callReviewed(ctx, session, digest, params)
	return result, errors.Join(err, session.Close())
}

func connect(ctx context.Context, transport mcp.Transport) (*mcp.ClientSession, error) {
	client := mcp.NewClient(&mcp.Implementation{Name: "h-hub", Version: "1"}, nil)
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("initialize MCP worker: %w", err)
	}
	return session, nil
}

func callReviewed(ctx context.Context, session *mcp.ClientSession, digest string, params *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	inventory, err := list(ctx, session)
	if err != nil {
		return nil, err
	}
	if inventory.Digest != digest || inventory.Tools[params.Name] == nil {
		return nil, errors.New("MCP tool inventory requires review")
	}
	result, err := session.CallTool(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("call reviewed MCP tool: %w", err)
	}
	return result, nil
}

func list(ctx context.Context, session *mcp.ClientSession) (Inventory, error) {
	tools := make(map[string]*mcp.Tool)
	params := &mcp.ListToolsParams{}
	for page := 0; page < 64; page++ {
		r, err := session.ListTools(ctx, params)
		if err != nil {
			return Inventory{}, fmt.Errorf("list MCP tools: %w", err)
		}
		for _, tool := range r.Tools {
			if tool == nil || tool.Name == "" || tool.InputSchema == nil || tools[tool.Name] != nil || len(tools) >= 256 {
				return Inventory{}, errors.New("invalid MCP tool inventory")
			}
			tools[tool.Name] = tool
		}
		if r.NextCursor == "" {
			return reviewedInventory(tools)
		}
		params.Cursor = r.NextCursor
	}
	return Inventory{}, errors.New("MCP inventory page limit exceeded")
}

func reviewedInventory(tools map[string]*mcp.Tool) (Inventory, error) {
	if len(tools) == 0 {
		return Inventory{}, errors.New("empty MCP tool inventory")
	}
	// The SDK decodes input and output schemas as maps. JSON sorts all map keys.
	raw, err := json.Marshal(tools)
	if err != nil {
		return Inventory{}, fmt.Errorf("encode MCP tool definitions: %w", err)
	}
	sum := sha256.Sum256(raw)
	return Inventory{Digest: hex.EncodeToString(sum[:]), Tools: tools}, nil
}
