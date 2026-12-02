package svc

import (
	"context"
	"fmt"
	"os"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/store"
	"gopkg.in/yaml.v3"
)

func renderTools(dir string, selection ToolsPassport, targets []string) error {
	if targets == nil {
		targets = []string{}
	}
	selection.Connectors = &targets
	raw, err := yaml.Marshal(selection)
	if err != nil {
		return fmt.Errorf("encode effective tools passport: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("open effective tools passport directory: %w", err)
	}
	defer root.Close() //nolint:errcheck // read-only directory descriptor
	if err := store.WriteAtomicFile(root, "tools.yaml", raw, 0o644); err != nil {
		return fmt.Errorf("render effective tools passport: %w", err)
	}
	return nil
}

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
