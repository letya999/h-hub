package svc

import (
	"context"
	"encoding/json"
	"fmt"

	herrors "github.com/letya999/h-hub/shared/errors"
)

const toolhiveIndex = toolhiveRawBranch + "pkg/catalog/toolhive/data/registry-upstream.json"

func (c CatalogRecipes) toolhiveServers(ctx context.Context) ([]catalogServer, error) {
	raw, err := readConfiguredCatalog(ctx, c.Sources, "toolhive", toolhiveIndex, catalogIndexLimit)
	if err != nil {
		return nil, herrors.Wrap(herrors.CodeUnavailable, "err.unavailable", err)
	}
	var index struct {
		Data struct{ Servers []catalogServer }
	}
	if err := json.Unmarshal(raw, &index); err != nil {
		return nil, herrors.Wrap(herrors.CodeUnavailable, "err.unavailable", fmt.Errorf("decode ToolHive index: %w", err))
	}
	return index.Data.Servers, nil
}
