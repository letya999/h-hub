package v1

type Client struct{}
type GetReq struct{}

func (c *Client) Get(ctx any, req GetReq) error { return c.call(ctx, "Get", req) }
