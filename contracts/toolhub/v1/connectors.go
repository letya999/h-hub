package v1

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"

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
	State      string `json:"state,omitempty"`
}

// RecipeImportReq names one pinned registry record: <registry>:<name>@<version>.
type RecipeImportReq struct {
	Ref      string           `json:"ref"`
	Package  *PackageRecipe   `json:"package,omitempty"`
	CLI      *CLIRecipe       `json:"cli,omitempty"`
	SSH      *ev1.SSHCommand  `json:"ssh,omitempty"`
	File     *ev1.FileCommand `json:"file,omitempty"`
	SSE      *SSERecipe       `json:"sse,omitempty"`
	Artifact *RecipeArtifact  `json:"artifact,omitempty"`
}

func (r RecipeImportReq) ArtifactRecipe() (Recipe, error) {
	if r.Artifact == nil || r.Ref != "" || r.Package != nil || r.CLI != nil || r.SSH != nil || r.File != nil || r.SSE != nil {
		return Recipe{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return r.Artifact.Recipe, r.Artifact.Validate()
}

func (r RecipeImportReq) PackageOnly() bool {
	return r.Package != nil && r.CLI == nil && r.SSH == nil && r.File == nil && r.SSE == nil
}

type CLIRecipe struct {
	Image       string               `json:"image"`
	Tool        string               `json:"tool"`
	WorkDir     string               `json:"workdir,omitempty"`
	Launch      wv1.CommandTemplate  `json:"launch"`
	Access      *ev1.ConnectorAccess `json:"access,omitempty"`
	Environment string               `json:"environment,omitempty"`
	Hosts       []string             `json:"hosts,omitempty"`
}

func (c CLIRecipe) Draft(name, version string) (Recipe, error) {
	r := Recipe{Registry: "command", Name: name, Version: version, Transport: "adapter:cli",
		Packaging: RecipePackaging{Kind: "oci", Image: c.Image},
		Launch:    RecipeLaunch{CLI: &c.Launch, WorkDir: c.WorkDir, Hosts: slices.Clone(c.Hosts)},
		Inventory: RecipeInventory{Tools: map[string]string{c.Tool: "connectors.manage"}}}
	if c.Access != nil {
		r.Requirements = []RecipeRequirement{HTTPRequirement(c.Access, c.Environment)}
	}
	if (c.Access == nil && c.Environment != "") || !r.Compatible() {
		return Recipe{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return r, nil
}

func SSHRecipe(name, version string, command ev1.SSHCommand) (Recipe, error) {
	if !command.Valid() || !ValidToolName(command.Tool) {
		return Recipe{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	recipe := Recipe{Registry: "command", Name: name, Version: version, Transport: "adapter:ssh",
		Packaging: RecipePackaging{Kind: "remote", Endpoint: "ssh://" + command.Address()},
		Launch:    RecipeLaunch{SSH: &command}, Inventory: RecipeInventory{Tools: map[string]string{command.Tool: "ssh.exec"}},
		Requirements: []RecipeRequirement{sshRequirement(command)}}
	return recipe, nil
}

type PackageRecipe struct {
	Lock    wv1.PackageLock      `json:"lock"`
	Module  string               `json:"module,omitempty"`
	Argv    []string             `json:"argv,omitempty"`
	Tools   []string             `json:"tools"`
	Access  *ev1.ConnectorAccess `json:"access,omitempty"`
	PeerEnv string               `json:"peer_env,omitempty"`
}

var pythonModule = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*(\.[a-zA-Z_][a-zA-Z0-9_]*)*$`)

func (p PackageRecipe) Draft(name, version string) (Recipe, error) {
	var out Recipe
	if err := p.Lock.Validate(); err != nil {
		return out, herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err)
	}
	tools, err := reviewedConnectorTools(p.Tools)
	if err != nil {
		return out, err
	}
	out = Recipe{Registry: "package", Name: name, Version: version, Transport: "stdio",
		Packaging: RecipePackaging{Kind: "package", Lock: p.Lock.Key()},
		Launch:    RecipeLaunch{Argv: []string{"/usr/bin/env", "PYTHONPATH=/hhub-package", "python3", "-m", p.Module}},
		Inventory: RecipeInventory{Tools: tools}}
	if p.Lock.MCPB != nil {
		return draftBundleLaunch(out, p)
	}
	if p.Access != nil || p.PeerEnv != "" {
		return Recipe{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if p.Lock.Git != nil {
		return draftGitLaunch(out, p)
	}
	if len(p.Argv) != 0 || !pythonModule.MatchString(p.Module) {
		return Recipe{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return out, nil
}

func reviewedConnectorTools(names []string) (map[string]string, error) {
	if len(names) == 0 || len(names) > 32 {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	tools := make(map[string]string, len(names))
	for _, name := range names {
		if !ValidToolName(name) || tools[name] != "" {
			return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		tools[name] = "connectors.manage"
	}
	return tools, nil
}

func draftBundleLaunch(r Recipe, p PackageRecipe) (Recipe, error) {
	if p.Module != "" || len(p.Argv) != 0 || p.Access == nil && p.PeerEnv != "" {
		return Recipe{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	r.Source, r.Packaging.Kind = p.Lock.URL, "mcpb"
	r.Launch = RecipeLaunch{Argv: p.Lock.MCPB.Program(), WorkDir: wv1.BundleDir}
	if p.Lock.MCPB.PythonLib {
		r.Launch.Argv = append([]string{"/usr/bin/env", "PYTHONPATH=" + wv1.BundleDir + "/server/lib"}, r.Launch.Argv...)
	}
	if !bundleAccessMatches(p) {
		return Recipe{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if p.Access != nil {
		if !p.Access.Valid() || p.Access.RemoteEndpoint != "" {
			return Recipe{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		r.Requirements = []RecipeRequirement{HTTPRequirement(p.Access, p.PeerEnv)}
		if !r.compatibleAccess("mcp", p.Access) {
			return Recipe{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
	}
	return r, nil
}

func bundleAccessMatches(p PackageRecipe) bool {
	mapping := p.Lock.MCPB.SecretEnv
	if len(mapping) == 0 {
		return true
	}
	if p.Access == nil || p.PeerEnv != strings.Join(slices.Sorted(maps.Keys(mapping)), ",") {
		return false
	}
	required := slices.Compact(slices.Sorted(maps.Values(mapping)))
	return slices.Equal(required, strings.Split(p.Access.Fields(), ","))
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
	Attempt   string `json:"attempt_state,omitempty"`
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
	RecipeExport    func(context.Context, RecipeExportReq) (RecipeArtifact, error)
	ListConnectors  func(context.Context, ListConnectorsReq) (ListConnectorsResp, error)
	DeleteConnector func(context.Context, DeleteConnectorReq) (DeleteConnectorResp, error)
}

// RecipeImport installs one deterministic registry draft into the operator catalog.
func (c *Client) RecipeImport(ctx context.Context, r RecipeImportReq) (RecipeImportResp, error) {
	var out RecipeImportResp
	err := c.call(ctx, "RecipeImport", r, &out)
	return out, err
}

// RecipeExport returns the portable form of one catalog revision.
func (c *Client) RecipeExport(ctx context.Context, r RecipeExportReq) (RecipeArtifact, error) {
	var out RecipeArtifact
	err := c.call(ctx, "RecipeExport", r, &out)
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
