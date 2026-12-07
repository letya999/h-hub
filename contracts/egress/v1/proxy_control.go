package v1

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"
)

const (
	ControlProxyLeaseOp  = "ControlProxyLease"
	OpenProxyLeaseAction = "open"
	CloseProxyLease      = "close"
	ProxyLeaseLifetime   = 2 * time.Minute
)

type ProxyLeaseControl struct {
	Token  string `json:"token"`
	Action string `json:"action"`
}

func (c Client) ControlProxyLease(ctx context.Context, req ProxyLeaseControl) error {
	digest := sha256.Sum256([]byte(req.Action + "\x00" + req.Token))
	return c.call(ctx, "ControlProxyLease", req, &struct{}{}, hex.EncodeToString(digest[:]))
}
