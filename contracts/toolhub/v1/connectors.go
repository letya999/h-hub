package v1

import "context"

// Recipe is the operator-approved, deterministic launch record. It carries
// references and metadata only — never a secret value.
type Recipe struct {
	Registry     string            `json:"registry"`
	Name         string            `json:"name"`
	Version      string            `json:"version"`
	Description  string            `json:"description,omitempty"`
	Image        string            `json:"image"`
	Executor     string            `json:"executor"`
	Argv         []string          `json:"argv"`
	Inventory    string            `json:"inventory,omitempty"`
	Tools        map[string]string `json:"tools"`
	Hosts        []string          `json:"hosts"`
	SecretFields []string          `json:"secret_fields"`
	Credential   string            `json:"credential,omitempty"`
	Digest       string            `json:"digest"`
}

// RecipeCandidate is one catalog or registry search hit.
type RecipeCandidate struct {
	Recipe     Recipe `json:"recipe"`
	Imported   bool   `json:"imported"`
	Compatible bool   `json:"compatible"`
	Reason     string `json:"reason,omitempty"`
}

// RecipeImportReq names one pinned registry record: <registry>:<name>@<version>.
type RecipeImportReq struct {
	Ref string `json:"ref"`
}

type RecipeImportResp struct {
	Recipe Recipe `json:"recipe"`
}

// ConnectorInfo is the owner-facing connector projection; no secret material.
type ConnectorInfo struct {
	ID        string `json:"id"`
	Target    string `json:"target"`
	Recipe    string `json:"recipe"`
	State     string `json:"state"`
	Inventory string `json:"inventory,omitempty"`
	Receipt   bool   `json:"receipt,omitempty"`
}

type ListConnectorsReq struct{}

type ListConnectorsResp struct {
	Connectors []ConnectorInfo `json:"connectors"`
}

type DeleteConnectorReq struct {
	Target string `json:"target"`
}

type DeleteConnectorResp struct {
	Connector ConnectorInfo `json:"connector"`
}

type ConnectorHandlers struct {
	RecipeImport    func(context.Context, RecipeImportReq) (RecipeImportResp, error)
	ListConnectors  func(context.Context, ListConnectorsReq) (ListConnectorsResp, error)
	DeleteConnector func(context.Context, DeleteConnectorReq) (DeleteConnectorResp, error)
}

// RecipeImport installs one deterministic registry draft into the operator catalog.
func (c *Client) RecipeImport(ctx context.Context, r RecipeImportReq) (RecipeImportResp, error) {
	var out RecipeImportResp
	err := c.call(ctx, "RecipeImport", r, &out)
	return out, err
}

// ListConnectors lists the owner scope's connectors.
func (c *Client) ListConnectors(ctx context.Context, r ListConnectorsReq) (ListConnectorsResp, error) {
	var out ListConnectorsResp
	err := c.call(ctx, "ListConnectors", r, &out)
	return out, err
}

// DeleteConnector starts or retries verified deletion of one target.
func (c *Client) DeleteConnector(ctx context.Context, r DeleteConnectorReq) (DeleteConnectorResp, error) {
	var out DeleteConnectorResp
	err := c.call(ctx, "DeleteConnector", r, &out)
	return out, err
}
