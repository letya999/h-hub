package svc

import (
	"context"
	"encoding/json"
	"fmt"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

// spec resolves the caller's current effective spec from
// spawn-controller — the single owner of policy. A live grant change
// lands here on the next call without a restart.
func (s *Server) spec(ctx context.Context, space string) (specView, string, error) {
	sc, err := s.spawnClient(ctx)
	if err != nil {
		return specView{}, "", err
	}
	res, err := sc.ResolveSpec(ctx, sv1.ResolveSpecReq{Space: space, IncludeCapabilities: true})
	if err != nil {
		return specView{}, "", fmt.Errorf("resolve spec: %w", err)
	}
	var v specView
	if err := json.Unmarshal([]byte(res.Spec), &v); err != nil {
		return specView{}, "", fmt.Errorf("spec decode: %w", err)
	}
	v.owner = res.Owner
	v.capabilities = res.Capabilities
	return v, res.Digest, nil
}

func (s *Server) notifyProjection(ctx context.Context, r sv1.RestartReq) (sv1.RestartResp, error) {
	if !auth.CanAct(httpapi.CallerScope(ctx), auth.Scope{Purpose: "service", Subject: "spawn-controller"}) {
		return sv1.RestartResp{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	c, err := s.spawnClient(ctx)
	if err != nil {
		return sv1.RestartResp{}, err
	}
	resp, err := c.RestartRequest(ctx, r)
	if err != nil {
		return resp, fmt.Errorf("request runtime restart: %w", err)
	}
	return resp, nil
}

func (s *Server) spawnClient(ctx context.Context) (*sv1.Client, error) {
	tok, err := s.toks.Token(ctx, "spawn-controller")
	if err != nil {
		return nil, fmt.Errorf("spawn service token: %w", err)
	}
	return &sv1.Client{T: sv1.HTTP{C: httpapi.NewClient(s.deps.SpawnURL, tok)}}, nil
}
