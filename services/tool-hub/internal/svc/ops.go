package svc

import (
	"context"
	"fmt"
	"slices"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

// admitCall answers whether one call is allowed. A denial is a
// normal answer with its receipt; only transport-level failures are
// errors.
func (s *Server) admitCall(ctx context.Context, r thv1.AdmitCallReq) (thv1.AdmitCallResp, error) {
	if err := herrors.Require(r.Run != "" && r.Digest != "" && r.Toolset != "" && r.Tool != "",
		"err.invalid-arg"); err != nil {
		return thv1.AdmitCallResp{}, err //nolint:wrapcheck // shared error form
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
	if err := herrors.Require(r.Run != "" && r.Digest != "" && r.Toolset != "" && r.Tool != "",
		"err.invalid-arg"); err != nil {
		return thv1.InvokeResp{}, err //nolint:wrapcheck // shared error form
	}
	d, err := s.admit(ctx, r.Run, r.Digest, r.Toolset, r.Tool)
	if err != nil {
		return thv1.InvokeResp{}, err
	}
	if !d.allowed {
		return thv1.InvokeResp{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	res, err := toolhubExec(ctx, s, toolCall{admission: d, name: r.Tool, args: r.Arguments, key: r.Key, language: r.Language})
	if err != nil {
		return thv1.InvokeResp{}, err
	}
	if d.ts.Executor != "" || d.ts.Provider == "connectors" || d.ts.Provider == "terminal" {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO memory_run_taint(run) VALUES($1) ON CONFLICT DO NOTHING`, d.claims.Run); err != nil {
			return thv1.InvokeResp{}, fmt.Errorf("record external tool result: %w", err)
		}
	}
	return thv1.InvokeResp{Result: res, Receipt: d.receipt}, nil
}
