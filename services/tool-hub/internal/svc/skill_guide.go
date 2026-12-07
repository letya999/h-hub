package svc

import (
	"context"

	regwire "github.com/letya999/h-hub/contracts/toolhub/registry"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

func currentSkillGuide(s *Server, ctx context.Context, c toolCall, capabilities map[string]string) (string, error) {
	p, err := s.projection(ctx, thv1.ProjectionReq{Run: c.claims.Run, Digest: c.claims.Digest})
	if err != nil {
		return "", err
	}
	return regwire.RenderSkillGuide(registry, p, capabilities), nil
}
