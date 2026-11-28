package v1

import (
	"context"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

type PrepareWorkspaceReq struct {
	Owner           string              `json:"owner"`
	Space           string              `json:"space"`
	Digest          string              `json:"digest"`
	Key             string              `json:"key"`
	Nodes           []sv1.WorkspaceNode `json:"nodes"`
	RequireTransfer bool                `json:"require_transfer,omitempty"`
}

type PrepareWorkspaceResp struct {
	Mounts []WorkspaceMount `json:"mounts"`
}

type WorkspaceMount struct {
	Subpath  string `json:"subpath"`
	Path     string `json:"path"`
	ReadOnly bool   `json:"read_only"`
}

type PurgeWorkspaceReq struct {
	Space string `json:"space"`
	Key   string `json:"key"`
}

func (c *Client) PrepareWorkspace(ctx context.Context, req PrepareWorkspaceReq) (PrepareWorkspaceResp, error) {
	var out PrepareWorkspaceResp
	err := c.call(ctx, "PrepareWorkspace", req, &out)
	return out, err
}

func (c *Client) PurgeWorkspace(ctx context.Context, req PurgeWorkspaceReq) error {
	return c.call(ctx, "PurgeWorkspace", req, &struct{}{})
}

// WorkspaceOps returns the storage operations callable by spawn-controller.
func WorkspaceOps(prepare func(context.Context, PrepareWorkspaceReq) (PrepareWorkspaceResp, error),
	purge func(context.Context, PurgeWorkspaceReq) error) map[string]httpapi.Handler {
	return map[string]httpapi.Handler{
		"PrepareWorkspace": op(prepare),
		"PurgeWorkspace": op(func(ctx context.Context, req PurgeWorkspaceReq) (struct{}, error) {
			return struct{}{}, purge(ctx, req)
		}),
	}
}
