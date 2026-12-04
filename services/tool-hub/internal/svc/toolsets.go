package svc

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	regwire "github.com/letya999/h-hub/contracts/toolhub/registry"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

//go:embed platform
var platformFS embed.FS

type toolCatalog = regwire.ToolCatalog
type toolset = regwire.Toolset
type toolDef = regwire.ToolDefinition

var registry = regwire.MustLoadToolCatalog(platformFS)

// specView decodes the grants, tools and config blocks of the
// effective spec owned by spawn-controller. The hub resolves it per
// request — no local policy copy is kept (rules 3-4).
type specView struct {
	catalog      toolCatalog
	Grants       grantsView          `json:"grants"`
	Tools        toolsView           `json:"tools"`
	Config       configView          `json:"config"`
	Workspace    sv1.WorkspacePolicy `json:"workspace"`
	owner        string
	capabilities map[string]string
}

type grantsView struct {
	Allow []string `json:"allow"`
}

type toolsView = thv1.Selection

// configView decodes config.approvals — the ask/auto/bypass leaf the
// owner-request module consumes.
type configView struct {
	Approvals approvalsView `json:"approvals"`
	Memory    mv1.Limits    `json:"memory"`
}

type approvalsView struct {
	Mode string `json:"mode"`
}

// project computes the projection for one resolved spec — a pure
// function, so the cache row keyed by digest is always safe. A tool
// whose capability is not granted is absent, not refused in place.
func (s specView) toolsCatalog() toolCatalog {
	if s.catalog != nil {
		return s.catalog
	}
	return registry
}

func (s specView) granted() map[string]bool {
	grants := map[string]bool{}
	for _, g := range s.Grants.Allow {
		grants[g] = true
	}
	return grants
}

type toolCall struct {
	admission
	name     string
	args     json.RawMessage
	key      string
	language string
}

// toolhubExec is the toolhub executor's provider dispatch: builtin
// echoes, ownerreq asks the human through the request module.
func toolhubExec(ctx context.Context, s *Server, c toolCall) (json.RawMessage, error) {
	if c.ts.Executor != "" {
		return invokeOCI(s, ctx, c)
	}
	switch c.ts.Provider {
	case "builtin":
		return builtinEcho(ctx, c.args)
	case "files":
		return s.invokeFiles(ctx, c)
	case "skills":
		return invokeSkills(s, ctx, c)
	case "terminal":
		return invokeTerminal(s, ctx, c)
	case "config":
		return s.invokeConfigEdit(ctx, c)
	case "ownerreq":
		return invokeOwnerRequest(ctx, s, c)
	case "connectors":
		return invokeConnectorTool(ctx, s, c)
	case "memory":
		return invokeMemory(s, ctx, c)
	}
	return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg"). //nolint:wrapcheck // shared error form
										With("provider", c.ts.Provider)
}

// builtinEcho returns the received argument object unchanged — no
// network, no files, no processes.
func builtinEcho(_ context.Context, args json.RawMessage) (json.RawMessage, error) {
	if len(args) == 0 {
		args = json.RawMessage("null")
	}
	out, err := json.Marshal(map[string]json.RawMessage{"echo": args})
	if err != nil {
		return nil, fmt.Errorf("echo marshal: %w", err)
	}
	return out, nil
}
