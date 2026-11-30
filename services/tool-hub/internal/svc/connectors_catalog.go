package svc

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"strings"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

var projectedConnectorName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

func connectorToolset(ctx context.Context, s *Server, space, digest string) (toolset, error) {
	base := registry["connectors"]
	connectors, err := liveConnectors(ctx, s.db, space)
	if err != nil {
		return base, err
	}
	for _, conn := range connectors {
		recipe, err := loadRecipe(ctx, s.db, conn.key)
		if err != nil {
			return base, fmt.Errorf("connector recipe %s: %w", conn.key, err)
		}
		schemas, err := connectorSchemas(ctx, s, conn, recipe, digest)
		if err != nil {
			return base, err
		}
		definitions, err := connectorDefinitions(conn, recipe, schemas)
		if err != nil {
			return base, err
		}
		base.Tools = append(base.Tools, definitions...)
	}
	return base, nil
}

func connectorDefinitions(conn connectorRow, recipe thv1.Recipe, schemas map[string]json.RawMessage) ([]toolDef, error) {
	var mapping map[string]string
	if err := json.Unmarshal(conn.tools, &mapping); err != nil {
		return nil, fmt.Errorf("connector tool map: %w", err)
	}
	definitions := make([]toolDef, 0, len(mapping))
	for projected, actual := range mapping {
		capability := recipe.Tools[actual]
		if capability == "" || !projectedConnectorName.MatchString(projected) {
			continue
		}
		params := schemas[actual]
		if recipe.Executor == "cli" {
			params = json.RawMessage(`{"type":"object"}`)
		}
		if len(params) == 0 {
			return nil, fmt.Errorf("connector %s tool %s has no input schema", conn.target, actual)
		}
		definitions = append(definitions, toolDef{Name: projected, Capability: capability, Parameters: params,
			Description: "Connector " + conn.target + ": " + actual, Target: conn.target, Actual: actual})
	}
	return definitions, nil
}

func connectorProjectionName(target, tool string) string {
	name := "conn_" + target + "_" + tool
	var b strings.Builder
	for _, r := range name {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

func connectorSchemas(ctx context.Context, s *Server, conn connectorRow, recipe thv1.Recipe, digest string) (map[string]json.RawMessage, error) {
	if recipe.Executor == "cli" {
		return nil, nil
	}
	if len(conn.schemas) > 0 {
		var schemas map[string]json.RawMessage
		if err := json.Unmarshal(conn.schemas, &schemas); err != nil {
			return nil, fmt.Errorf("decode connector input schemas: %w", err)
		}
		return schemas, nil
	}
	if conn.inventory == "" {
		return nil, fmt.Errorf("active MCP connector has no approved inventory")
	}
	probe, err := probeConnector(ctx, s, conn, recipe, digest)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(probe.Schemas)
	if err != nil {
		return nil, fmt.Errorf("encode connector input schemas: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE connectors SET inventory_schemas=$2
		WHERE id=$1 AND inventory_schemas IS NULL AND inventory=$3`, conn.id, raw, conn.inventory); err != nil {
		return nil, fmt.Errorf("store connector input schemas: %w", err)
	}
	return probe.Schemas, nil
}

func cloneCatalogWithConnectors(spec specView, ts toolset) specView {
	if spec.catalog == nil {
		spec.catalog = maps.Clone(registry)
	}
	spec.catalog["connectors"] = ts
	return spec
}
