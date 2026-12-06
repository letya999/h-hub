package svc

import (
	"context"
	"fmt"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
)

func configuredCatalogURL(sources ev1.CatalogSources, provider, canonical string) (string, error) {
	var declared, prefix string
	switch provider {
	case "mcp":
		declared, prefix = sources.MCPRegistry, registryServers
	case "toolhive":
		declared, prefix = sources.ToolHive, toolhiveRawBranch
	case "smithery":
		declared, prefix = sources.Smithery, smitheryCatalog
	default:
		return "", fmt.Errorf("unknown catalog provider")
	}
	if declared == "" {
		return "", fmt.Errorf("catalog destination is absent from installation data")
	}
	suffix, ok := strings.CutPrefix(canonical, prefix)
	if !ok || suffix == "" || strings.HasPrefix(suffix, "/") {
		return "", fmt.Errorf("catalog path does not belong to the selected provider")
	}
	if strings.HasPrefix(suffix, "?") {
		return strings.TrimSuffix(declared, "/") + suffix, nil
	}
	return declared + suffix, nil
}

func readConfiguredCatalog(ctx context.Context, sources ev1.CatalogSources, provider, canonical string, limit int64) ([]byte, error) {
	target, err := configuredCatalogURL(sources, provider, canonical)
	if err != nil {
		return nil, err
	}
	u, err := publicURL(target)
	if err != nil {
		return nil, fmt.Errorf("parse installed catalog destination: %w", err)
	}
	return downloadLimit(ctx, publicClient(u.Host), target, nil, limit)
}
