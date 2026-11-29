package svc

import (
	"context"
	"fmt"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

func (s *Server) projectTools(ctx context.Context, sp spaceRow, p Passports) (thv1.ProjectionResp, error) {
	if len(p.Tools.Core)+len(p.Tools.Extended) == 0 {
		return thv1.ProjectionResp{Digest: sp.digest}, nil
	}
	issuer := &idv1.Client{T: idv1.HTTP{C: httpapi.NewClient(s.deps.Identity, "")}}
	token, err := issuer.IssueServiceToken(ctx, s.sub, "tool-hub", newID("projection"), s.deps.SelfKey)
	if err != nil {
		return thv1.ProjectionResp{}, fmt.Errorf("authorize tool projection: %w", err)
	}
	hub := &thv1.Client{T: thv1.HTTP{C: httpapi.NewClientTimeout(p.Config.ToolURL, token.Token, thv1.ProjectionTimeout)}}
	out, err := hub.Projection(ctx, thv1.ProjectionReq{Space: sp.id, Digest: sp.digest})
	if err != nil {
		return thv1.ProjectionResp{}, fmt.Errorf("project launch tools: %w", err)
	}
	if sp.digest != out.Digest {
		return thv1.ProjectionResp{}, fmt.Errorf("launch tool projection digest changed")
	}
	return out, nil
}
