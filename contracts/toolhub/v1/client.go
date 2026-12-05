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
	var out AdmitCallResp
	err := c.call(ctx, "AdmitCall", r, &out)
	return out, err
}

// Projection lists the tools visible for the spec digest.
func (c *Client) Projection(ctx context.Context, r ProjectionReq) (ProjectionResp, error) {
	var out ProjectionResp
	err := c.call(ctx, "Projection", r, &out)
	return out, err
}

// Invoke runs one admitted call through the executor.
func (c *Client) Invoke(ctx context.Context, r InvokeReq) (InvokeResp, error) {
	var out InvokeResp
	err := c.call(ctx, "Invoke", r, &out)
	return out, err
}

// call routes one op through the transport and wraps transport
// failures once, keeping the shared error form in the chain.
func (c *Client) NotifyProjection(ctx context.Context, r sv1.RestartReq) (sv1.RestartResp, error) {
	var out sv1.RestartResp
	err := c.call(ctx, "NotifyProjection", r, &out)
	return out, err
}

func (c *Client) call(ctx context.Context, op string, req, resp any) error {
	if err := c.T.Call(ctx, op, req, resp); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	return nil
}
