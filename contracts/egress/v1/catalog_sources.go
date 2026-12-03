package v1

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// CatalogSources is the installation's set of catalog destinations.
type CatalogSources struct {
	MCPRegistry    string `json:"mcp_registry" yaml:"mcp_registry"`
	ToolHive       string `json:"toolhive" yaml:"toolhive"`
	Smithery       string `json:"smithery" yaml:"smithery"`
	DockerArtifact string `json:"docker_artifact" yaml:"docker_artifact"`
}

func (s CatalogSources) Validate() error {
	for name, value := range map[string]string{"mcp_registry": s.MCPRegistry, "toolhive": s.ToolHive, "smithery": s.Smithery} {
		if !catalogBase(value) {
			return fmt.Errorf("invalid HTTPS catalog origin %s", name)
		}
	}
	if s.DockerArtifact == "" || strings.ContainsAny(s.DockerArtifact, " \t\r\n?#$") {
		return fmt.Errorf("invalid Docker catalog artifact reference")
	}
	return nil
}

func catalogBase(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && len(raw) <= 480 && !strings.Contains(raw, "$") && u.Scheme == "https" && u.Host != "" && u.User == nil && !u.ForceQuery &&
		u.RawQuery == "" && u.Fragment == "" && strings.HasSuffix(raw, "/")
}

func (s CatalogSources) Encode() (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return "", fmt.Errorf("encode catalog origins: %w", err)
	}
	return string(raw), nil
}

func ParseCatalogSources(raw string) (CatalogSources, error) {
	var sources CatalogSources
	if err := json.Unmarshal([]byte(raw), &sources); err != nil {
		return sources, fmt.Errorf("decode catalog origins: %w", err)
	}
	return sources, sources.Validate()
}
