package v1

import "context"

type CheckGrantReq struct {
	Owner, Space, ConnectorTarget string
	Capabilities                  []string
}

type CheckGrantResp struct {
	Passport string
}

func CheckGrant(ctx context.Context, c *Client, r CheckGrantReq) (CheckGrantResp, error) {
	var out CheckGrantResp
	err := call(c.T, ctx, "CheckGrant", r, &out)
	return out, err
}
