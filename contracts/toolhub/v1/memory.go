package v1

import (
	"context"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
)

type MemoryContextReq struct {
	Run    string   `json:"run"`
	Digest string   `json:"digest"`
	Query  string   `json:"query,omitempty"`
	Refs   []string `json:"refs,omitempty"`
}

func (c *Client) MemoryContext(ctx context.Context, req MemoryContextReq) (mv1.RecallResp, error) {
	var out mv1.RecallResp
	err := c.call(ctx, "MemoryContext", req, &out)
	return out, err
}
