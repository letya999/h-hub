package svc

import (
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/edges"
	"github.com/letya999/h-hub/shared/httpapi"
)

func workspaceEndpoint(t *testing.T, ops ...string) (string, func(string) *httpapi.Client) {
	t.Helper()
	dir := t.TempDir()
	return dir, startWorkspaceEndpoint(t, nil, dir, t.TempDir(), ops...)
}

func startWorkspaceEndpoint(t *testing.T, db *sql.DB, dir, projections string, ops ...string) func(string) *httpapi.Client {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(100, 0)
	rules := map[string]bool{}
	for _, op := range ops {
		rules[op] = true
	}
	s := New("tool-hub", db, Deps{WorkspaceDir: dir, SkillProjectionsDir: projections, Issuer: pub, Now: func() time.Time { return now },
		Edges: edges.Table{"tool-hub": {"spawn-controller": rules, "task-engine": rules}}}, nil)
	server := httptest.NewServer(s.Mux())
	t.Cleanup(server.Close)
	return func(sub string) *httpapi.Client {
		if sub == "" {
			return httpapi.NewClient(server.URL, "")
		}
		payload, err := json.Marshal(idv1.ServiceClaims{
			Sub: sub, Aud: []string{"tool-hub"}, Exp: now.Add(time.Minute).Unix(), Kid: idv1.Kid(pub),
		})
		if err != nil {
			t.Fatal(err)
		}
		token, err := auth.Sign(key, "service", payload)
		if err != nil {
			t.Fatal(err)
		}
		return httpapi.NewClient(server.URL, token)
	}
}
