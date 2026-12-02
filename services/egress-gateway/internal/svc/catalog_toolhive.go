package svc

import (
	"context"
	"encoding/json"
	"fmt"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const toolhiveIndex = "https://raw.githubusercontent.com/" + toolhiveRepo + "main/pkg/catalog/toolhive/data/registry-upstream.json"
const toolhiveIndexLimit = 8 << 20

func (c CatalogRecipes) discoverToolHiveOCI(ctx context.Context, image inspectedImage) (ev1.CatalogRecord, error) {
	var out ev1.CatalogRecord
	raw, err := downloadLimit(ctx, publicClient(), toolhiveIndex, nil, toolhiveIndexLimit)
	if err != nil {
		return out, herrors.Wrap(herrors.CodeUnavailable, "err.unavailable", err)
	}
	var index struct {
		Data struct{ Servers []catalogServer }
	}
	if err := json.Unmarshal(raw, &index); err != nil {
		return out, herrors.Wrap(herrors.CodeUnavailable, "err.unavailable", fmt.Errorf("decode ToolHive index: %w", err))
	}
	candidates := toolhiveImages(image, index.Data.Servers)
	candidate, err := selectRegistryImage(ctx, image, candidates, resolveImage)
	if err != nil {
		return out, err
	}
	return c.catalogOCIRecord("toolhive", toolhiveIndex, image, candidate)
}

func toolhiveImages(image inspectedImage, servers []catalogServer) []registryImageCandidate {
	var out []registryImageCandidate
	for _, server := range servers {
		if len(server.Name) <= 180 && recordName.MatchString(server.Name) && recordVersion.MatchString(server.Version) {
			out = appendPublishedImages(out, image, registryVersion{Server: server})
		}
	}
	return out
}
