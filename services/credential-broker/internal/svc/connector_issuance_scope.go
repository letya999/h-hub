package svc

import (
	"context"
	"fmt"
	"slices"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

func egressConnectorLease(s connectorFormOps, ctx context.Context, r cv1.AcquireConnectorReq) (cv1.AcquireResp, error) {
	p := httpapi.PrincipalFrom(ctx)
	if p == nil || p.Purpose != "service" || p.Sub != "egress-gateway" || r.InspectInventory && r.Operation != "mcp" {
		return cv1.AcquireResp{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return s.acquireConnector(ctx, r)
}

func authorizeConnectorLease(s connectorFormOps, ctx context.Context, f connectorForm, req cv1.AcquireConnectorReq) (string, error) {
	if req.InspectInventory && (req.Verify || req.Binding.Capability != "" || req.Route != "") {
		return "", herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	plan := f.plan
	if (plan != (cv1.ConnectorBindingPlan{}) || req.InspectInventory) && !plan.Authorizes(req) {
		return "", herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if s.deps.CheckGrant == nil {
		return "", herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	grant, err := connectorGrantRequest(f, req)
	if err != nil {
		return "", err
	}
	reply, err := s.deps.CheckGrant(ctx, grant)
	if err != nil {
		return "", fmt.Errorf("verify current connector grant: %w", err)
	}
	if reply.Passport == "" {
		return "", herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return reply.Passport, nil
}

func connectorGrantRequest(f connectorForm, req cv1.AcquireConnectorReq) (sv1.CheckGrantReq, error) {
	active := req.Binding.Capability
	grant := sv1.CheckGrantReq{Owner: f.binding.Owner, Space: f.binding.Space, Capabilities: connectorLeaseCapabilities(f)}
	if active != "" && f.plan.Capabilities != "" && !slices.Contains(grant.Capabilities, active) {
		return sv1.CheckGrantReq{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	switch {
	case req.InspectInventory || req.Verify && f.plan.Target != "":
		grant.Capabilities = []string{"connectors.manage"}
	case active != "":
		grant.Capabilities, grant.ConnectorTarget = []string{active}, f.plan.Target
	case f.plan.Target != "":
		return sv1.CheckGrantReq{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return grant, nil
}

func connectorLeaseCapabilities(f connectorForm) []string {
	if f.plan.Capabilities != "" {
		return strings.Split(f.plan.Capabilities, ",")
	}
	if strings.HasPrefix(f.binding.Scope, "ssh:") {
		return []string{"ssh.exec"}
	}
	return []string{"connectors.manage"}
}
