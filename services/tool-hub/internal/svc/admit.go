package svc

import (
	"context"
	"fmt"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

// admission is one decided call: the bound run claims, the ledger
// receipt and the verdict.
type admission struct {
	ts         toolset
	claims     idv1.RunClaims
	receipt    thv1.Receipt
	allowed    bool
	specDigest string
	memory     mv1.Limits
}

// admit decides one call and writes its receipt: the run token binds
// the caller to one run and one spec digest, the current effective
// spec supplies the grants, and the registry says which capability
// the tool needs. The decision reads first and judges after — never
// under a lock.
func (s *Server) admit(ctx context.Context, run, digest,
	tsName, name string) (admission, error) {
	claims, err := s.runClaims(ctx, run, digest)
	if err != nil {
		return admission{}, err
	}
	return admitClaims(ctx, s, claims, tsName, name)
}

func admitClaims(ctx context.Context, s *Server, claims idv1.RunClaims, tsName, name string) (admission, error) {
	spec, specDigest, err := toolSpec(s, ctx, claims.Space, tsName)
	if err != nil {
		return admission{}, err
	}
	selected, err := spec.toolsCatalog().SelectedToolsets(spec.Tools)
	if err != nil {
		return admission{}, fmt.Errorf("select admitted toolsets: %w", err)
	}
	allowed, caps, reason := spec.toolsCatalog().DecideToolRights(selected, spec.granted(), tsName, name)
	receipt, err := s.record(ctx, receiptRow{
		space: claims.Space, run: claims.Run, job: claims.Job,
		reqDigest: claims.Digest, specDigest: specDigest,
		toolset: tsName, tool: name, caps: caps,
		allowed: allowed, reason: reason})
	if err != nil {
		return admission{}, err
	}
	return admission{ts: spec.toolsCatalog()[tsName], claims: claims, receipt: receipt, allowed: allowed, specDigest: specDigest, memory: spec.Config.Memory}, nil
}

// runClaims binds the run token to the request: the token must name
// this run and digest and carry tool-hub in its audience.
func (s *Server) runClaims(ctx context.Context, run, digest string) (idv1.RunClaims, error) {
	c, err := idv1.RunScope(httpapi.PrincipalFrom(ctx), s.sub)
	if err != nil || c.Run != run || c.Digest != digest {
		return idv1.RunClaims{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return c, nil
}
