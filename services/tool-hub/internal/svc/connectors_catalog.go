package svc

import (
	"context"
	"fmt"
	"maps"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

func connectorToolset(ctx context.Context, s *Server, space string, selection thv1.Selection) (toolset, error) {
	base := registry["connectors"]
	connectors, err := liveConnectors(ctx, s.db, space)
	if err != nil {
		return base, err
	}
	for _, conn := range connectors {
		if !selection.SelectsConnector(conn.target) {
			continue
		}
		recipe, err := loadRecipe(ctx, s.db, conn.key)
		if err != nil {
			return base, fmt.Errorf("connector recipe %s: %w", conn.key, err)
		}
		if !recipe.Compatible() {
			continue
		}
		definitions, err := connectorDefinitions(conn, recipe)
		if err != nil {
			return base, err
		}
		base.Tools = append(base.Tools, definitions...)
	}
	return base, nil
}

func connectorDefinitions(conn connectorRow, recipe thv1.Recipe) ([]toolDef, error) {
	projected, err := thv1.ProjectConnectorTools(recipe, conn.tools, conn.schemas)
	if err != nil {
		return nil, fmt.Errorf("project connector %s: %w", conn.target, err)
	}
	definitions := make([]toolDef, 0, len(projected))
	for _, item := range projected {
		definitions = append(definitions, toolDef{Name: item.Name, Capability: item.Capability, Parameters: item.Schema,
			Description: "Connector " + conn.target + ": " + item.Tool, Target: conn.target, ConnectorID: conn.id, Actual: item.Tool, ReadOnly: item.ReadOnly})
	}
	return definitions, nil
}

func cloneCatalogWithConnectors(spec specView, ts toolset) specView {
	if spec.catalog == nil {
		spec.catalog = maps.Clone(registry)
	}
	spec.catalog["connectors"] = ts
	return spec
}
