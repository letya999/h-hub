// Package reference makes the pinned MCP acceptance data available to tests.
package reference

import (
	"embed"
	"fmt"

	"gopkg.in/yaml.v3"
)

//go:embed mcp.yaml registry/*.registry
var assets embed.FS

type MCPServer struct {
	Target    string
	Recipe    string
	Image     string
	Inventory string
	Snapshot  Snapshot
}

type Snapshot struct {
	File   string
	URL    string
	SHA256 string
}

func MCP() ([]MCPServer, error) {
	var config struct{ Servers []MCPServer }
	raw, err := assets.ReadFile("mcp.yaml")
	if err != nil {
		return nil, fmt.Errorf("read MCP reference manifest: %w", err)
	}
	if err := yaml.Unmarshal(raw, &config); err != nil {
		return nil, fmt.Errorf("decode MCP reference manifest: %w", err)
	}
	return config.Servers, nil
}
