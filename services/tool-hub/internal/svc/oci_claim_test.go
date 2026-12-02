package svc

import (
	"context"
	"testing"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

type recoveringWorkerClaim struct {
	calls int
	want  sv1.ClaimWorkerReq
	t     *testing.T
}

func (c *recoveringWorkerClaim) Call(_ context.Context, op string, req, resp any) error {
	c.t.Helper()
	if op != "ClaimWorker" || req != c.want {
		c.t.Fatalf("unexpected operation or changed worker identity: %s, %v", op, req)
	}
	c.calls++
	if c.calls == 1 {
		return herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	result, ok := resp.(*sv1.ClaimWorkerResp)
	if !ok {
		c.t.Fatalf("unexpected claim response type %T", resp)
	}
	*result = sv1.ClaimWorkerResp{Ready: true, SocketSlot: 1, Token: "ready", Lease: c.want.Key}
	return nil
}

func TestWorkerClaimSurvivesTransientUnavailabilityBeforeDispatch(t *testing.T) {
	t.Parallel()
	req := sv1.ClaimWorkerReq{Owner: "owner", Space: "space", Digest: "digest", Profile: "mcp", Key: "one-lease"}
	peer := &recoveringWorkerClaim{t: t, want: req}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	got, err := sv1.ClaimRetryableWorker(ctx, &sv1.Client{T: peer}, req, time.Second)
	if err != nil || !got.Ready || got.Lease != req.Key || peer.calls != 2 {
		t.Fatalf("worker claim did not recover the same lease: %+v, calls=%d, err=%v", got, peer.calls, err)
	}
}
