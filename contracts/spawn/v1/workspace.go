package v1

import (
	"context"
	"encoding/json"
)

type EditConfigReq struct {
	Owner   string          `json:"owner"`
	Space   string          `json:"space"`
	Digest  string          `json:"digest"`
	Key     string          `json:"key"`
	Setting string          `json:"setting"`
	Value   json.RawMessage `json:"value"`
}

func (c *Client) EditConfig(ctx context.Context, req EditConfigReq) (ActivateResp, error) {
	var out ActivateResp
	err := call(c.T, ctx, "EditConfig", req, &out)
	return out, err
}
