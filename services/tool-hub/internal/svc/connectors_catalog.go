package svc

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"strings"
)

var projectedConnectorName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

func connectorToolset(ctx context.Context, s *Server, space string) (toolset, error) {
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
		var mapping map[string]string
		if err := json.Unmarshal(conn.tools, &mapping); err != nil {
			return base, fmt.Errorf("connector tool map: %w", err)
		}
		for projected, actual := range mapping {
			capability := recipe.Tools[actual]
			if capability == "" || !projectedConnectorName.MatchString(projected) {
				continue
			}
			base.Tools = append(base.Tools, toolDef{Name: projected, Capability: capability,
				Description: "Connector " + conn.target + ": " + actual,
				Parameters:  json.RawMessage(`{"type":"object"}`),
				Target:      conn.target, Actual: actual})
		}
	}
	return base, nil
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

func decodeConnectorToolMap(raw json.RawMessage) (map[string]string, error) {
	out := map[string]string{}
	if len(raw) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("connector tool map decode: %w", err)
	}
	return out, nil
}

func cloneCatalogWithConnectors(spec specView, ts toolset) specView {
	if spec.catalog == nil {
		spec.catalog = maps.Clone(registry)
	}
	spec.catalog["connectors"] = ts
	return spec
}
