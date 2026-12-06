package v1

import (
	"context"
	"slices"
	"testing"
)

// Conformance runs every contract case as a subtest.
func Conformance(t *testing.T, mk func(t *testing.T) *Client) {
	t.Helper()
	ctx := context.Background()
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			run(t, ctx, mk(t))
		})
	}
}

var cases = map[string]func(*testing.T, context.Context, *Client){
	"set_acquire_revoke_and_list": caseRoundtrip,
	"acquire_unknown_ref":         caseAcquireUnknown,
	"revoke_unknown_lease":        caseRevokeUnknown,
	"invalid_input":               caseInvalid,
}

func caseRoundtrip(t *testing.T, ctx context.Context, c *Client) {
	set, err := c.SetSecret(ctx, SetSecretReq{Name: "round-trip", Value: "secret-value"})
	if err != nil {
		t.Fatalf("set secret: %v", err)
	}
	if set.Ref != "cred://builtin/platform/round-trip" || set.Version < 1 {
		t.Fatalf("unexpected set result: %+v", set)
	}
	acq, err := c.Acquire(ctx, AcquireReq{Ref: set.Ref})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if acq.Lease == "" || acq.Fields["value"] != "secret-value" {
		t.Fatalf("unexpected acquire: %+v", acq)
	}
	if acq.ExpiresAt == 0 {
		t.Fatal("expiry unset")
	}
	if _, err := c.Revoke(ctx, RevokeReq{Lease: acq.Lease}); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := c.Revoke(ctx, RevokeReq{Lease: acq.Lease}); err == nil {
		t.Fatal("second revoke should fail")
	}
	res, err := c.ListConnections(ctx, ListConnectionsReq{})
	want := Connection{Name: "round-trip", Type: "api-key", Ref: set.Ref, Version: set.Version}
	if err != nil || !slices.Contains(res.Connections, want) {
		t.Fatalf("credential missing from listing: %+v %v", res.Connections, err)
	}
}

func caseAcquireUnknown(t *testing.T, ctx context.Context, c *Client) {
	if _, err := c.Acquire(ctx, AcquireReq{
		Ref: "cred://builtin/platform/absent"}); err == nil {
		t.Fatal("expected error")
	}
}

func caseRevokeUnknown(t *testing.T, ctx context.Context, c *Client) {
	if _, err := c.Revoke(ctx, RevokeReq{Lease: "lease-absent"}); err == nil {
		t.Fatal("expected error")
	}
}

func caseInvalid(t *testing.T, ctx context.Context, c *Client) {
	if _, err := c.SetSecret(ctx, SetSecretReq{}); err == nil {
		t.Fatal("empty set should fail")
	}
	if _, err := c.Acquire(ctx, AcquireReq{}); err == nil {
		t.Fatal("empty acquire should fail")
	}
}
