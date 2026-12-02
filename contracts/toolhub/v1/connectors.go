package v1

import (
	"context"
	"regexp"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

// Recipe is the operator-approved, deterministic launch record. It carries
// references and metadata only — never a secret value.
type Recipe struct {
	Registry     string               `json:"registry"`
	Name         string               `json:"name"`
	Version      string               `json:"version"`
	Description  string               `json:"description,omitempty"`
	Image        string               `json:"image"`
	RemoteURL    string               `json:"remote_url,omitempty"`
	OAuth        *ev1.RemoteOAuth     `json:"oauth,omitempty"`
	Access       *ev1.ConnectorAccess `json:"access,omitempty"`
	PeerEnv      string               `json:"peer_env,omitempty"`
	PackageKey   string               `json:"package_key,omitempty"`
	Command      *ev1.Command         `json:"command,omitempty"`
	Executor     string               `json:"executor"`
	Argv         []string             `json:"argv"`
	WorkDir      string               `json:"work_dir,omitempty"`
	Inventory    string               `json:"inventory,omitempty"`
	Tools        map[string]string    `json:"tools"`
	Hosts        []string             `json:"hosts"`
	SecretFields []string             `json:"secret_fields"`
	Credential   string               `json:"credential,omitempty"`
	Digest       string               `json:"digest"`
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
	Ref     string         `json:"ref"`
	Package *PackageRecipe `json:"package,omitempty"`
	Command *ev1.Command   `json:"command,omitempty"`
}

func CommandRecipe(name, version string, command ev1.Command) (Recipe, error) {
	recipe := Recipe{Registry: "command", Name: name, Version: version, Executor: "command", Command: &command}
	switch {
	case command.ValidCLI():
		recipe.Tools = map[string]string{"git_head": "connectors.manage"}
	case command.ValidSSH():
		recipe.Tools = map[string]string{"utc_time": "ssh.exec"}
	default:
		return Recipe{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return recipe, nil
}

type PackageRecipe struct {
	Lock   wv1.PackageLock `json:"lock"`
	Module string          `json:"module"`
	Tools  []string        `json:"tools"`
}

var pythonModule = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*(\.[a-zA-Z_][a-zA-Z0-9_]*)*$`)

func (p PackageRecipe) Draft(name, version string) (Recipe, error) {
	var out Recipe
	if !pythonModule.MatchString(p.Module) || len(p.Tools) == 0 || len(p.Tools) > 32 {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	tools := make(map[string]string, len(p.Tools))
	for _, name := range p.Tools {
		if !ValidToolName(name) || tools[name] != "" {
			return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		tools[name] = "connectors.manage"
	}
	return Recipe{Registry: "package", Name: name, Version: version, Executor: "mcp",
		Argv: []string{"/usr/bin/env", "PYTHONPATH=/hhub-package", "python3", "-m", p.Module}, Tools: tools, PackageKey: p.Lock.Key()}, nil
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
	Request   string `json:"request_id,omitempty"`
	Deadline  int64  `json:"deadline,omitempty"`
	Durable   bool   `json:"durable,omitempty"`
}

type ListConnectorsReq struct {
	IncludeHistory bool `json:"include_history,omitempty"`
}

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
