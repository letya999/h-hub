package v1

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

// Transport is the call plumbing below the typed client.
type Transport interface {
	Call(ctx context.Context, op string, req, resp any) error
}

// HTTP calls a peer over the shared client.
type HTTP struct{ C *httpapi.Client }

// Call posts one operation request.
func (t HTTP) Call(ctx context.Context, op string, req, resp any) error {
	call := httpapi.Call{Method: http.MethodPost, Path: "/v1/" + op, Req: req, Resp: resp, Limit: httpapi.MaxBody}
	if op == "RecipeImport" || op == "RecipeExport" {
		raw, err := json.Marshal(req)
		if err != nil {
			return fmt.Errorf("encode recipe request: %w", err)
		}
		call.Key = fmt.Sprintf("%s-%x", op, sha256.Sum256(raw))
	}
	err := t.C.DoLimit(ctx, call)
	if err != nil {
		return fmt.Errorf("call %s: %w", op, err)
	}
	return nil
}

// Client is the typed caller surface of the contract.
type Client struct{ T Transport }

// AdmitCall asks whether one tool call is allowed.
func (c *Client) AdmitCall(ctx context.Context, r AdmitCallReq) (AdmitCallResp, error) {
	return call(ctx, c, "AdmitCall", r, new(AdmitCallResp))
}

// Projection lists the tools visible for the spec digest.
func (c *Client) Projection(ctx context.Context, r ProjectionReq) (ProjectionResp, error) {
	return call(ctx, c, "Projection", r, new(ProjectionResp))
}

// Invoke runs one admitted call through the executor.
func (c *Client) Invoke(ctx context.Context, r InvokeReq) (InvokeResp, error) {
	return call(ctx, c, "Invoke", r, new(InvokeResp))
}

// NotifyProjection delivers the current live tool projection.
func (c *Client) NotifyProjection(ctx context.Context, r sv1.RestartReq) (sv1.RestartResp, error) {
	return call(ctx, c, "NotifyProjection", r, new(sv1.RestartResp))
}

func call[T any](ctx context.Context, c *Client, op string, req any, out *T) (T, error) {
	if err := c.T.Call(ctx, op, req, out); err != nil {
		return *out, fmt.Errorf("%s: %w", op, err)
	}
	return *out, nil
}
