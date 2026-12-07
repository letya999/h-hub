package svc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

// admitCall returns policy denials with their receipt.
func (s *Server) admitCall(ctx context.Context, r thv1.AdmitCallReq) (thv1.AdmitCallResp, error) {
	if err := herrors.Require(r.Run != "" && r.Digest != "" && r.Toolset != "" && r.Tool != "",
		"err.invalid-arg"); err != nil {
		return thv1.AdmitCallResp{}, err
	}
	d, err := s.admit(ctx, r.Run, r.Digest, r.Toolset, r.Tool)
	if err != nil {
		return thv1.AdmitCallResp{}, err
	}
	out := thv1.AdmitCallResp{Allowed: d.allowed, Receipt: d.receipt}
	if !d.allowed {
		out.Reason = "err.tool-denied"
	}
	return out, nil
}

// projection filters tools by the current grants and enriches opted-in run requests.
func (s *Server) projection(ctx context.Context, r thv1.ProjectionReq) (thv1.ProjectionResp, error) {
	if err := r.Validate(); err != nil {
		return thv1.ProjectionResp{}, err //nolint:wrapcheck // contract error
	}
	if r.Space != "" {
		return s.launchProjection(ctx, r)
	}
	claims, err := s.runClaims(ctx, r.Run, r.Digest)
	if err != nil {
		return thv1.ProjectionResp{}, err
	}
	spec, specDigest, err := toolSpec(s, ctx, claims.Space, "")
	if err != nil {
		return thv1.ProjectionResp{}, err
	}
	p, err := projectSpec(ctx, s, claims.Space, spec, specDigest)
	if err != nil || !r.IncludeGuidance {
		return p, err
	}
	return p, connectorRecipeGuidance(ctx, s, p)
}

func projectSpec(ctx context.Context, s *Server, space string, spec specView, specDigest string) (thv1.ProjectionResp, error) {
	if spec.catalog == nil {
		if p, ok, err := s.cachedProjection(ctx, specDigest); err != nil || ok {
			return p, err
		}
	}
	p, err := spec.toolsCatalog().Project(spec.Tools, spec.granted())
	if err != nil {
		return thv1.ProjectionResp{}, fmt.Errorf("project admitted tools: %w", err)
	}
	p.Digest = specDigest
	if spec.catalog != nil {
		return p, nil
	}
	if len(p.Core)+len(p.Extended)+len(p.Native) == 0 {
		return thv1.ProjectionResp{}, thv1.EmptyProjection() //nolint:wrapcheck // preserve the typed contract refusal
	}
	return p, s.cacheProjection(ctx, space, specDigest, p)
}

func (s *Server) launchProjection(ctx context.Context, r thv1.ProjectionReq) (thv1.ProjectionResp, error) {
	if !auth.CanAct(httpapi.CallerScope(ctx), auth.Scope{Purpose: "service", Subject: "spawn-controller"}) {
		return thv1.ProjectionResp{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	spec, digest, err := toolSpec(s, ctx, r.Space, "")
	if err != nil {
		return thv1.ProjectionResp{}, err
	}
	if digest != r.Digest {
		return thv1.ProjectionResp{}, herrors.New(herrors.CodeStale, "err.stale")
	}
	p, err := spec.toolsCatalog().Project(spec.Tools, spec.granted())
	if err != nil {
		return thv1.ProjectionResp{}, fmt.Errorf("project launch tools: %w", err)
	}
	p.Digest = digest
	for _, item := range slices.Concat(p.Core, p.Extended) {
		def, _ := spec.toolsCatalog().Lookup(item.Toolset, item.Name)
		if def.Target != "" && !slices.Contains(p.ActiveConnectors, def.Target) {
			p.ActiveConnectors = append(p.ActiveConnectors, def.Target)
		}
	}
	slices.Sort(p.ActiveConnectors)
	for _, name := range spec.Tools.Names() {
		if spec.Tools.Executor(name) == "harness" {
			continue
		}
		for _, definition := range spec.toolsCatalog()[name].Tools {
			p.Catalog = append(p.Catalog, definition.Info(name))
		}
	}
	return p, nil
}

func (s *Server) invoke(ctx context.Context, r thv1.InvokeReq) (thv1.InvokeResp, error) {
	if slices.Contains([]string{r.Run, r.Digest, r.Toolset, r.Tool}, "") {
		return thv1.InvokeResp{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	d, err := s.admit(ctx, r.Run, r.Digest, r.Toolset, r.Tool)
	if err != nil {
		return thv1.InvokeResp{}, err
	}
	if !d.allowed {
		return thv1.InvokeResp{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	c := toolCall{admission: d, name: r.Tool, args: r.Arguments, key: r.Key, language: r.Language}
	if replay, found, err := projectedConnectorReplay(ctx, s, c); found || err != nil {
		return replay, err
	}
	return executeAdmittedTool(ctx, s, c)
}

func executeAdmittedTool(ctx context.Context, s *Server, c toolCall) (thv1.InvokeResp, error) {
	def := projectedConnectorDef(c)
	if def.ConnectorID != "" {
		if def.ReadOnly {
			return runTool(ctx, s, c, true)
		}
		return requestConnectorWrite(ctx, s, c)
	}
	external := c.ts.Executor != ""
	if external && !strings.HasSuffix(def.Capability, ".read") || slices.Contains(reviewedEffects, c.name) {
		pending, err := approveToolEffect(ctx, s, c, ownerreq.ActionProposal{})
		if pending != nil || err != nil {
			return thv1.InvokeResp{Result: pending, Receipt: c.receipt, OwnerApproval: pending != nil}, err
		}
	}
	return runTool(ctx, s, c, external)
}

func runTool(ctx context.Context, s *Server, c toolCall, external bool) (thv1.InvokeResp, error) {
	res, err := toolhubExec(ctx, s, c)
	if errors.Is(err, errTerminalApprovalPending) {
		return thv1.InvokeResp{Result: res, Receipt: c.receipt, OwnerApproval: true}, nil
	}
	if err != nil {
		return thv1.InvokeResp{}, err
	}
	return completeToolResult(ctx, s, c, res, external)
}

func completeToolResult(ctx context.Context, s *Server, c toolCall, res json.RawMessage, external bool) (thv1.InvokeResp, error) {
	if external || c.ts.Provider == "terminal" || c.name == "search_web" {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO memory_run_taint(run) SELECT $1 UNION SELECT 'job:' || $2 WHERE $2 <> '' ON CONFLICT DO NOTHING`,
			c.claims.Run, c.claims.Job); err != nil {
			return thv1.InvokeResp{}, fmt.Errorf("record external tool result: %w", err)
		}
	}
	return thv1.InvokeResp{Result: res, Receipt: c.receipt}, nil
}
