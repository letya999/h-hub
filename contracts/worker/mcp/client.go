// Package mcptools checks tool inventories on the authenticated MCP session used for a call.
package mcptools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"

	herrors "github.com/letya999/h-hub/shared/errors"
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

// DescriptionsFor projects the descriptions of the schema-reviewed tools so
// the owner reviews the text the model will read.
func (i Inventory) DescriptionsFor(schemas map[string]json.RawMessage) map[string]string {
	var out map[string]string
	for name := range schemas {
		tool := i.Tools[name]
		if tool == nil || tool.Description == "" {
			continue
		}
		if out == nil {
			out = make(map[string]string, len(schemas))
		}
		out[name] = tool.Description
	}
	return out
}

// ReadOnlyFor returns the reviewed names whose peers explicitly declare reads.
func (i Inventory) ReadOnlyFor(schemas map[string]json.RawMessage) []string {
	var readonly []string
	for name := range schemas {
		tool := i.Tools[name]
		if tool != nil && tool.Annotations != nil && tool.Annotations.ReadOnlyHint &&
			(tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint) {
			readonly = append(readonly, name)
		}
	}
	slices.Sort(readonly)
	return readonly
}

// Probe initializes a fresh MCP session and reads every tools/list page.
func Probe(ctx context.Context, transport mcp.Transport) (Inventory, error) {
	session, err := connect(ctx, transport)
	if err != nil {
		return Inventory{}, err
	}
	inventory, err := session.inventory(ctx)
	return inventory, errors.Join(err, session.Close())
}

// Call checks the approved inventory on the session used for the tool call.
func Call(ctx context.Context, transport mcp.Transport, digest string, params *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	if params == nil || params.Name == "" || digest == "" {
		return nil, errors.New("missing approved tool or inventory")
	}
	session, err := connect(ctx, transport)
	if err != nil {
		return nil, err
	}
	result, err := session.callReviewed(ctx, digest, params)
	return result, errors.Join(err, session.Close())
}

const inventoryChanged = "connector-inventory-changed"

func InventoryChangeError() *herrors.Error {
	return herrors.New(herrors.CodeStale, "err.connector-inventory-changed").With("reason", inventoryChanged)
}

// IsInventoryChange recognizes the stable wire reason across localized service errors.
func IsInventoryChange(err error) bool {
	var detail *herrors.Error
	return errors.As(err, &detail) && detail.Code == herrors.CodeStale && detail.Details["reason"] == inventoryChanged
}

type reviewedSession struct {
	*mcp.ClientSession
	changed atomic.Bool
}

func connect(ctx context.Context, transport mcp.Transport) (*reviewedSession, error) {
	state := &reviewedSession{}
	opts := &mcp.ClientOptions{ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) {
		state.changed.Store(true)
	}}
	client := mcp.NewClient(&mcp.Implementation{Name: "h-hub", Version: "1"}, opts)
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("initialize MCP worker: %w", err)
	}
	state.ClientSession = session
	return state, nil
}

func (s *reviewedSession) callReviewed(ctx context.Context, digest string, params *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	if err := s.checkInventory(ctx, digest, params.Name); err != nil {
		return nil, err
	}
	result, err := s.CallTool(ctx, params)
	// A peer may omit list-change notifications or deliver them late.
	if err == nil || s.changed.Load() {
		if checkErr := s.checkInventory(ctx, digest, params.Name); checkErr != nil {
			return nil, checkErr
		}
	}
	if err != nil {
		return nil, fmt.Errorf("call reviewed MCP tool: %w", err)
	}
	return result, nil
}

func (s *reviewedSession) checkInventory(ctx context.Context, digest, tool string) error {
	inventory, err := s.inventory(ctx)
	if err != nil {
		return err
	}
	if inventory.Digest != digest {
		return InventoryChangeError()
	}
	if inventory.Tools[tool] == nil {
		return herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return nil
}

func (s *reviewedSession) inventory(ctx context.Context) (Inventory, error) {
	for range 2 {
		s.changed.Store(false)
		found, err := list(ctx, s.ClientSession)
		if err != nil || !s.changed.Load() {
			return found, err
		}
	}
	return Inventory{}, herrors.New(herrors.CodeUnavailable, "err.unavailable")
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
