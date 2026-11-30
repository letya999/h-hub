package svc

import (
	"context"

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

// projection lists the tools the model may see under the caller's
// spec: every selected toolset, each tool filtered by the spec's
// grants. An ungranted tool does not exist for the model — it is
// absent, not refused. An empty projection is itself a refusal.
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
	return projectSpec(ctx, s, claims.Space, spec, specDigest)
}

func projectSpec(ctx context.Context, s *Server, space string, spec specView, specDigest string) (thv1.ProjectionResp, error) {
	if spec.catalog != nil {
		p, err := project(spec)
		p.Digest = specDigest
		return p, err
	}
	dynamicConnectors := spec.Tools.Executor("connectors") == "toolhub"
	if p, ok, err := reusableProjection(ctx, s, specDigest, dynamicConnectors); err != nil || ok {
		return p, err
	}
	p, err := project(spec)
	if err != nil {
		return thv1.ProjectionResp{}, err
	}
	if len(p.Core)+len(p.Extended)+len(p.Native) == 0 {
		return thv1.ProjectionResp{}, thv1.EmptyProjection() //nolint:wrapcheck // preserve the typed contract refusal
	}
	p.Digest = specDigest
	if dynamicConnectors {
		return p, nil
	}
	if err := s.cacheProjection(ctx, space, specDigest, p); err != nil {
		return thv1.ProjectionResp{}, err
	}
	return p, nil
}

func reusableProjection(ctx context.Context, s *Server, digest string, dynamic bool) (thv1.ProjectionResp, bool, error) {
	if dynamic {
		return thv1.ProjectionResp{}, false, nil
	}
	p, ok, err := s.cachedProjection(ctx, digest)
	return p, ok, err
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
	p, err := project(spec)
	if err != nil {
		return thv1.ProjectionResp{}, err
	}
	p.Digest = digest
	for _, name := range spec.Tools.Names() {
		if spec.Tools.Executor(name) == "harness" {
			continue
		}
		for _, definition := range spec.toolsCatalog()[name].Tools {
			p.Catalog = append(p.Catalog, toolInfo(name, definition))
		}
	}
	return p, nil
}

// invoke runs one call through tool-hub, after
// the same admission AdmitCall would give. A denial is forbidden.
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
	ts := d.toolset
	res, err := toolhubExec(ctx, s,
		toolCall{ts: ts, name: r.Tool, claims: d.claims, args: r.Arguments, receipt: d.receipt,
			specDigest: d.specDigest, key: r.Key})
	if err != nil {
		return thv1.InvokeResp{}, err
	}
	return thv1.InvokeResp{Result: res, Receipt: d.receipt}, nil
}
