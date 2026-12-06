package v1

import (
	"context"
	"fmt"
	"net/http"

	"github.com/letya999/h-hub/shared/httpapi"
)

type Transport interface {
	Call(context.Context, string, any, any) error
}
type HTTP struct{ C *httpapi.Client }

func (t HTTP) Call(ctx context.Context, op string, req, resp any) error {
	if err := t.C.Do(ctx, http.MethodPost, "/v1/"+op, req, resp); err != nil {
		return fmt.Errorf("call %s: %w", op, err)
	}
	return nil
}

type Client struct{ T Transport }

func call[T any](ctx context.Context, wire Transport, op string, req any, out *T) (T, error) {
	if err := wire.Call(ctx, op, req, out); err != nil {
		return *out, fmt.Errorf("credential %s: %w", op, err)
	}
	return *out, nil
}

func (c *Client) Acquire(ctx context.Context, r AcquireReq) (AcquireResp, error) {
	return call(ctx, c.T, "Acquire", r, &AcquireResp{})
}

func (c *Client) Revoke(ctx context.Context, r RevokeReq) (RevokeResp, error) {
	return call(ctx, c.T, "Revoke", r, &RevokeResp{})
}

func (c *Client) ListConnections(ctx context.Context, r ListConnectionsReq) (ListConnectionsResp, error) {
	return call(ctx, c.T, "ListConnections", r, &ListConnectionsResp{})
}

func (c *Client) SetSecret(ctx context.Context, r SetSecretReq) (SetSecretResp, error) {
	return call(ctx, c.T, "SetSecret", r, &SetSecretResp{})
}

func (c *Client) Snapshot(ctx context.Context, r SnapshotReq) (SnapshotResp, error) {
	return call(ctx, c.T, "Snapshot", r, &SnapshotResp{})
}
