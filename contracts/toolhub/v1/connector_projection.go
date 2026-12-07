package v1

import (
	"encoding/json"
	"fmt"
	"slices"
)

type ConnectorProjection struct {
	Name, Tool, Capability, Description string
	Schema                              json.RawMessage
	ReadOnly                            bool
}

func ProjectConnectorTools(recipe Recipe, tools, schemas json.RawMessage) ([]ConnectorProjection, error) {
	var inputs map[string]json.RawMessage
	if recipe.Executor() != "cli" {
		if len(schemas) == 0 {
			return nil, nil // Older installs reconstruct schemas on restart.
		}
		if err := json.Unmarshal(schemas, &inputs); err != nil {
			return nil, fmt.Errorf("decode connector input schemas: %w", err)
		}
	}
	var mapping map[string]string
	if err := json.Unmarshal(tools, &mapping); err != nil {
		return nil, fmt.Errorf("decode connector tool map: %w", err)
	}
	out := make([]ConnectorProjection, 0, len(mapping))
	for projected, actual := range mapping {
		capability := recipe.Inventory.Tools[actual]
		if capability == "" || !ValidToolName(projected) {
			continue
		}
		input := inputs[actual]
		if recipe.Executor() == "cli" {
			input = json.RawMessage(`{"type":"object"}`)
		}
		if len(input) == 0 {
			return nil, fmt.Errorf("connector tool %s has no input schema", actual)
		}
		out = append(out, ConnectorProjection{Name: projected, Tool: actual, Capability: connectorToolGrant(capability), Schema: input,
			ReadOnly: slices.Contains(recipe.Inventory.ReadOnly, actual)})
	}
	return out, nil
}

func connectorToolGrant(capability string) string {
	if capability == "tools.use" || capability == "connectors.manage" {
		return ConnectorUse
	}
	return capability
}
