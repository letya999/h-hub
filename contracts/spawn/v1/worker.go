package v1

import (
	"context"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

type ClaimWorkerReq struct {
	Owner   string        `json:"owner"`
	Space   string        `json:"space"`
	Digest  string        `json:"digest"`
	Profile string        `json:"profile"`
	Key     string        `json:"key"`
	Skill   *wv1.SkillRun `json:"skill,omitempty"`
	Launch  *wv1.Profile  `json:"launch,omitempty"`
	Scope   string        `json:"scope,omitempty"`
}

type ClaimWorkerResp struct {
	Worker     string `json:"worker"`
	Generation string `json:"generation"`
	Lease      string `json:"lease"`
	Ready      bool   `json:"ready"`
	SocketSlot int    `json:"socket_slot,omitempty"`
	Token      string `json:"token,omitempty"`
}

type WorkerLeaseReq struct {
	Owner      string `json:"owner"`
	Space      string `json:"space"`
	Worker     string `json:"worker"`
	Generation string `json:"generation"`
	Lease      string `json:"lease"`
	Action     string `json:"action"`
}

const (
	RenewWorkerLease   = "renew"
	ReleaseWorkerLease = "release"
	RetireWorkerLease  = "retire"
)

type WorkerLeaseResp struct {
	OK bool `json:"ok"`
}

// VerifyWorkerReq verifies one worker key or seals and verifies a connector scope.
type VerifyWorkerReq struct {
	Owner  string `json:"owner"`
	Space  string `json:"space"`
	Worker string `json:"worker,omitempty"`
	Scope  string `json:"scope,omitempty"`
}

// VerifyWorkerResp is the owning service's absence verdict; Detail explains a negative.
type VerifyWorkerResp struct {
	Absent bool   `json:"absent"`
	Detail string `json:"detail,omitempty"`
}

type WorkerHandlers struct {
	Claim  func(context.Context, ClaimWorkerReq) (ClaimWorkerResp, error)
	Lease  func(context.Context, WorkerLeaseReq) (WorkerLeaseResp, error)
	Verify func(context.Context, VerifyWorkerReq) (VerifyWorkerResp, error)
}

func (c *Client) ClaimWorker(ctx context.Context, r ClaimWorkerReq) (ClaimWorkerResp, error) {
	var out ClaimWorkerResp
	err := call(c, ctx, "ClaimWorker", r, &out)
	return out, err
}

func (c *Client) WorkerLease(ctx context.Context, r WorkerLeaseReq) (WorkerLeaseResp, error) {
	var out WorkerLeaseResp
	err := call(c, ctx, "WorkerLease", r, &out)
	return out, err
}

// VerifyWorker checks absence at the owning service.
func (c *Client) VerifyWorker(ctx context.Context, r VerifyWorkerReq) (VerifyWorkerResp, error) {
	var out VerifyWorkerResp
	err := call(c, ctx, "VerifyWorker", r, &out)
	return out, err
}
