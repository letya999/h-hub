package v1

import (
	"context"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

type PrepareSkillWorkerReq struct {
	Space  string       `json:"space"`
	Worker string       `json:"worker"`
	Key    string       `json:"key"`
	Skill  wv1.SkillRun `json:"skill"`
}

type PrepareSkillWorkerResp struct {
	Subpath string   `json:"subpath"`
	Slots   []string `json:"slots,omitempty"`
}

type PurgeSkillWorkerReq struct {
	Space  string `json:"space"`
	Worker string `json:"worker"`
	Key    string `json:"key"`
}

func (c *Client) PrepareSkillWorker(ctx context.Context, req PrepareSkillWorkerReq) (PrepareSkillWorkerResp, error) {
	var out PrepareSkillWorkerResp
	err := c.call(ctx, "PrepareSkillWorker", req, &out)
	return out, err
}

func (c *Client) PurgeSkillWorker(ctx context.Context, req PurgeSkillWorkerReq) error {
	return c.call(ctx, "PurgeSkillWorker", req, &struct{}{})
}

func SkillWorkerOps(prepare func(context.Context, PrepareSkillWorkerReq) (PrepareSkillWorkerResp, error),
	purge func(context.Context, PurgeSkillWorkerReq) error) map[string]httpapi.Handler {
	return map[string]httpapi.Handler{
		"PrepareSkillWorker": op(prepare),
		"PurgeSkillWorker": op(func(ctx context.Context, req PurgeSkillWorkerReq) (struct{}, error) {
			return struct{}{}, purge(ctx, req)
		}),
	}
}
