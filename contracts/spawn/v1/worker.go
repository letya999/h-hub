package v1

import (
	"context"
	"encoding/json"
	"fmt"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

type ClaimWorkerReq struct {
	Owner     string        `json:"owner"`
	Space     string        `json:"space"`
	Digest    string        `json:"digest"`
	Profile   string        `json:"profile"`
	Key       string        `json:"key"`
	Skill     *wv1.SkillRun `json:"skill,omitempty"`
	Launch    *wv1.Profile  `json:"launch,omitempty"`
	Scope     string        `json:"scope,omitempty"`
	Admission string        `json:"admission,omitempty"`
}

const (
	ClaimWorkerOp    = "ClaimWorker"
	PinWorkerImageOp = "PinWorkerImage"
)

// AdmissionBody covers the operation and wire body with one signature.
func (r ClaimWorkerReq) AdmissionBody(operation string) ([]byte, error) {
	r.Admission = ""
	data, err := json.Marshal(r)
	if err != nil {
		return nil, fmt.Errorf("encode worker request: %w", err)
	}
	return append([]byte(operation+"\x00"), data...), nil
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
	Pin    func(context.Context, ClaimWorkerReq) (struct{}, error)
	Build  func(context.Context, wv1.PackageLock) (PackageImage, error)
}

type PackageImage struct {
	Image string `json:"image"`
}

func BuildPackage(ctx context.Context, c *Client, lock wv1.PackageLock) (PackageImage, error) {
	var out PackageImage
	err := call(c, ctx, "BuildPackage", lock, &out)
	return out, err
}

func (c *Client) PinWorkerImage(ctx context.Context, r ClaimWorkerReq) error {
	return call(c, ctx, "PinWorkerImage", r, nil)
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
