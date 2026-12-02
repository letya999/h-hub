//go:build hhubdb && libsqlite3

package svc

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/edges"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/seal"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestAcquireRefusesUndeclaredServiceReference(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.broker-leases.reference-scope")
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "broker.db"), "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close() //nolint:errcheck // read-write fixture
	issuer, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sealer, err := seal.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	const caller, broker = "channel-hub", "credential-broker"
	const allowed = "cred://builtin/platform/telegram-bot-token"
	const refused = "cred://builtin/platform/cliproxy-key"
	s := New(broker, db, Deps{Now: time.Now, Issuer: issuer, Sealer: sealer,
		AcquireRefs: map[string]map[string]bool{caller: {allowed: true}},
		EdgeTab:     edges.Table{broker: {caller: {"Acquire": true}}}}, nil)
	for _, item := range []struct{ ref, name string }{{allowed, "telegram-bot-token"}, {refused, "cliproxy-key"}} {
		if _, err := s.storeSecretValue(t.Context(), item.ref, item.name, item.name); err != nil {
			t.Fatal(err)
		}
	}
	tok, err := auth.Sign(key, "service", fmt.Appendf(nil, `{"sub":%q,"aud":[%q],"exp":%d}`, caller, broker, time.Now().Add(time.Minute).Unix()))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(s.Mux())
	defer server.Close()
	c := &cv1.Client{T: cv1.HTTP{C: httpapi.NewClient(server.URL, tok)}}
	if res, err := c.Acquire(t.Context(), cv1.AcquireReq{Ref: allowed}); err != nil || res.Fields["value"] != "telegram-bot-token" || res.Lease == "" {
		t.Fatalf("approved lease was refused: %v", err)
	}
	res, err := c.Acquire(t.Context(), cv1.AcquireReq{Ref: refused})
	testkit.Deny(t, "adr.broker-leases.reference-scope",
		herrors.CodeOf(err) == herrors.CodeForbidden && len(res.Fields) == 0 && res.Lease == "")
}
