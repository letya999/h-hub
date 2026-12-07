//go:build hhubdb && libsqlite3

package svc

import (
	"crypto/ed25519"
	"crypto/rand"
	"net/http/httptest"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	"github.com/letya999/h-hub/shared/edges"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestAcquireRefusesUndeclaredServiceReference(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.broker-leases.reference-scope")
	s := connectorFormTestBroker(t)
	issuer, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const caller = "channel-hub"
	const allowed = "cred://builtin/platform/telegram-bot-token"
	const refused = "cred://builtin/platform/cliproxy-key"
	s.deps.Issuer = issuer
	s.deps.AcquireRefs = map[string]map[string]bool{caller: {allowed: true}}
	s.deps.EdgeTab = edges.Table{s.sub: {caller: {"Acquire": true}}}
	for _, item := range []struct{ ref, name string }{{allowed, "telegram-bot-token"}, {refused, "cliproxy-key"}} {
		if _, err := s.storeSecretValue(t.Context(), item.ref, item.name, item.name); err != nil {
			t.Fatal(err)
		}
	}
	server := httptest.NewServer(s.Mux())
	t.Cleanup(server.Close)
	c := leaseClient(t, server.URL, key, caller)
	if res, err := c.Acquire(t.Context(), cv1.AcquireReq{Ref: allowed}); err != nil || res.Fields["value"] != "telegram-bot-token" || res.Lease == "" {
		t.Fatalf("approved lease was refused: %v", err)
	}
	res, err := c.Acquire(t.Context(), cv1.AcquireReq{Ref: refused})
	testkit.Deny(t, "adr.broker-leases.reference-scope",
		herrors.CodeOf(err) == herrors.CodeForbidden && len(res.Fields) == 0 && res.Lease == "")
}
