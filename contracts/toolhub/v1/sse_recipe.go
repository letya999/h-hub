package v1

import (
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

type SSERecipe struct {
	Endpoint string               `json:"endpoint"`
	Messages ev1.SSEMessages      `json:"messages"`
	Access   *ev1.ConnectorAccess `json:"access,omitempty"`
	Tools    []string             `json:"tools"`
}

func (s SSERecipe) Draft(name, version string) (Recipe, error) {
	r, err := DraftCatalogRecipe(ev1.CatalogRecord{Source: "remote", Name: name, Version: version,
		RemoteURL: s.Endpoint, SSE: &s.Messages, Access: s.Access}, ev1.Image{})
	if err != nil || !r.Compatible() {
		return Recipe{}, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	r.Inventory.Tools, err = reviewedConnectorTools(s.Tools)
	if err != nil {
		return Recipe{}, err
	}
	r.Digest = r.ContentDigest()
	return r, nil
}
