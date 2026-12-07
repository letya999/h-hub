package v1

import (
	"context"
	"fmt"
	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	"net/http"

	"github.com/letya999/h-hub/shared/httpapi"
)

const FormProgressOp = "ConnectorFormProgress"

func ConnectorFormProgressHandler(fn func(context.Context, cv1.FormProgressReq) (cv1.ConnectorFormState, error)) httpapi.Handler {
	return op(fn)
}

func ConnectorFormProgress(ctx context.Context, c *httpapi.Client, req cv1.FormProgressReq) (cv1.ConnectorFormState, error) {
	var out cv1.ConnectorFormState
	err := c.DoLimit(ctx, httpapi.Call{Method: http.MethodPost, Path: "/v1/ConnectorFormProgress",
		Key: req.Binding.Request + "-connector-progress", Req: req, Resp: &out, Limit: httpapi.MaxBody})
	if err != nil {
		return out, fmt.Errorf("read connector activation: %w", err)
	}
	return out, nil
}
