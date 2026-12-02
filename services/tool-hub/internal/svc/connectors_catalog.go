package svc

import (
	"context"
	"encoding/json"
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
	var schemas map[string]json.RawMessage
	if recipe.Executor() != "cli" {
		if len(conn.schemas) == 0 {
			return nil, nil // explicit restart reconstructs inventories from older installs
		}
		if err := json.Unmarshal(conn.schemas, &schemas); err != nil {
			return nil, fmt.Errorf("decode connector input schemas: %w", err)
		}
	}
	var mapping map[string]string
	if err := json.Unmarshal(conn.tools, &mapping); err != nil {
		return nil, fmt.Errorf("connector tool map: %w", err)
	}
	definitions := make([]toolDef, 0, len(mapping))
	for projected, actual := range mapping {
		capability := recipe.Inventory.Tools[actual]
		if capability == "" || !thv1.ValidToolName(projected) {
			continue
		}
		params := schemas[actual]
		if recipe.Executor() == "cli" {
			params = json.RawMessage(`{"type":"object"}`)
		}
		description := "Connector " + conn.target + ": " + actual
		if len(params) == 0 {
			return nil, fmt.Errorf("connector %s tool %s has no input schema", conn.target, actual)
		}
		definitions = append(definitions, toolDef{Name: projected, Capability: capability, Parameters: params,
			Description: description, Target: conn.target, ConnectorID: conn.id, Actual: actual})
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
