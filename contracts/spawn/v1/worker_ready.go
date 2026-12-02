package v1

import (
	"context"
	"errors"
	"fmt"
	"time"

	herrors "github.com/letya999/h-hub/shared/errors"
)

func ClaimReadyWorker(ctx context.Context, c *Client, req ClaimWorkerReq) (ClaimWorkerResp, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	wait := time.NewTicker(50 * time.Millisecond)
	defer wait.Stop()
	for {
		res, err := c.ClaimWorker(ctx, req)
		if err != nil {
			return res, fmt.Errorf("claim worker: %w", err)
		}
		if res.Ready {
			if res.SocketSlot <= 0 || res.Token == "" {
				return res, herrors.New(herrors.CodeUnavailable, "err.unavailable")
			}
			return res, nil
		}
		select {
		case <-ctx.Done():
			return res, fmt.Errorf("await worker readiness: %w", ctx.Err())
		case <-wait.C:
		}
	}
}

// Reuse the lease key when a claim response is lost or a retiring generation still owns the slot.
func ClaimRetryableWorker(ctx context.Context, c *Client, req ClaimWorkerReq, limit time.Duration) (ClaimWorkerResp, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		w, err := ClaimReadyWorker(ctx, c, req)
		code := herrors.CodeOf(err)
		if err == nil || (!errors.Is(err, context.DeadlineExceeded) && code != herrors.CodeConflict && code != herrors.CodeCapacity && code != herrors.CodeUnavailable) {
			return w, err
		}
		select {
		case <-ctx.Done():
			return w, fmt.Errorf("await available OCI worker: %w", err)
		case <-tick.C:
		}
	}
}
