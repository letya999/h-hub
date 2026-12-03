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
	Registry     string              `json:"registry"`
	Name         string              `json:"name"`
	Version      string              `json:"version"`
	Description  string              `json:"description,omitempty"`
	Source       string              `json:"source,omitempty"`
	Packaging    RecipePackaging     `json:"packaging"`
	Transport    string              `json:"transport"`
	Launch       RecipeLaunch        `json:"launch,omitzero"`
	Inventory    RecipeInventory     `json:"inventory,omitzero"`
	Requirements []RecipeRequirement `json:"requirements,omitempty"`
	Digest       string              `json:"digest,omitempty"`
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
	Ref     string           `json:"ref"`
	Package *PackageRecipe   `json:"package,omitempty"`
	CLI     *CLIRecipe       `json:"cli,omitempty"`
	SSH     *ev1.SSHCommand  `json:"ssh,omitempty"`
	File    *ev1.FileCommand `json:"file,omitempty"`
}

type CLIRecipe struct {
	Image       string               `json:"image"`
	Tool        string               `json:"tool"`
	WorkDir     string               `json:"workdir,omitempty"`
	Launch      wv1.CommandTemplate  `json:"launch"`
	Access      *ev1.ConnectorAccess `json:"access,omitempty"`
	Environment string               `json:"environment,omitempty"`
}

func (c CLIRecipe) Draft(name, version string) (Recipe, error) {
	r := Recipe{Registry: "command", Name: name, Version: version, Transport: "adapter:cli",
		Packaging: RecipePackaging{Kind: "oci", Image: c.Image},
		Launch:    RecipeLaunch{CLI: &c.Launch, WorkDir: c.WorkDir},
		Inventory: RecipeInventory{Tools: map[string]string{c.Tool: "connectors.manage"}}}
	if c.Access != nil {
		r.Requirements = []RecipeRequirement{HTTPRequirement(c.Access, c.Environment)}
	}
	if (c.Access == nil && c.Environment != "") || !r.Compatible() {
		return Recipe{}, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	return r, nil
}

func SSHRecipe(name, version string, command ev1.SSHCommand) (Recipe, error) {
	if !command.Valid() || !ValidToolName(command.Tool) {
		return Recipe{}, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	recipe := Recipe{Registry: "command", Name: name, Version: version, Transport: "adapter:ssh",
		Packaging: RecipePackaging{Kind: "remote", Endpoint: "ssh://" + command.Address()},
		Launch:    RecipeLaunch{SSH: &command}, Inventory: RecipeInventory{Tools: map[string]string{command.Tool: "ssh.exec"}},
		Requirements: []RecipeRequirement{sshRequirement(command)}}
	return recipe, nil
}

type PackageRecipe struct {
	Lock   wv1.PackageLock `json:"lock"`
	Module string          `json:"module,omitempty"`
	Argv   []string        `json:"argv,omitempty"`
	Tools  []string        `json:"tools"`
}

var pythonModule = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*(\.[a-zA-Z_][a-zA-Z0-9_]*)*$`)

func (p PackageRecipe) Draft(name, version string) (Recipe, error) {
	var out Recipe
	if len(p.Tools) == 0 || len(p.Tools) > 32 {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if err := p.Lock.Validate(); err != nil {
		return out, herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err)
	}
	tools := make(map[string]string, len(p.Tools))
	for _, name := range p.Tools {
		if !ValidToolName(name) || tools[name] != "" {
			return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		tools[name] = "connectors.manage"
	}
	out = Recipe{Registry: "package", Name: name, Version: version, Transport: "stdio",
		Packaging: RecipePackaging{Kind: "package", Lock: p.Lock.Key()},
		Launch:    RecipeLaunch{Argv: []string{"/usr/bin/env", "PYTHONPATH=/hhub-package", "python3", "-m", p.Module}},
		Inventory: RecipeInventory{Tools: tools}}
	if p.Lock.Git != nil {
		return draftGitLaunch(out, p)
	}
	if len(p.Argv) != 0 || !pythonModule.MatchString(p.Module) {
		return Recipe{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return out, nil
}

func draftGitLaunch(r Recipe, p PackageRecipe) (Recipe, error) {
	if p.Module != "" || !wv1.ValidGitProgram(p.Argv) {
		return Recipe{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	r.Source = p.Lock.URL
	r.Packaging.Kind, r.Packaging.Commit = "git", p.Lock.Git.Commit
	r.Launch = RecipeLaunch{Argv: p.Argv, WorkDir: wv1.GitSourceDir}
	return r, nil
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
