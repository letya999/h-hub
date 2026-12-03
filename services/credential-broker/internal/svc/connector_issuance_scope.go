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
	if p == nil || p.Purpose != "service" || p.Sub != "egress-gateway" {
		return cv1.AcquireResp{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return s.acquireConnector(ctx, r)
}

func authorizeConnectorLease(s connectorFormOps, ctx context.Context, f connectorForm, req cv1.AcquireConnectorReq) (string, error) {
	plan := f.plan
	if plan != (cv1.ConnectorBindingPlan{}) && !plan.Authorizes(req) {
		return "", herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if s.deps.CheckGrant == nil {
		return "", herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	capabilities := connectorLeaseCapabilities(f)
	if active := req.Binding.Capability; active != "" {
		if plan.Capabilities != "" && !slices.Contains(capabilities, active) {
			return "", herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		capabilities = []string{active}
	}
	reply, err := s.deps.CheckGrant(ctx, sv1.CheckGrantReq{Owner: f.binding.Owner, Space: f.binding.Space,
		Capabilities: capabilities})
	if err != nil {
		return "", fmt.Errorf("verify current connector grant: %w", err)
	}
	if reply.Passport == "" {
		return "", herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return reply.Passport, nil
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
