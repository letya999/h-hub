//go:build hhubdb

package svc

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestExtractionIsScopedAndIdempotent(t *testing.T) {
	t.Parallel()
	f := openMemory(t)
	calls := extractionFixture(t, f)
	req := extractionRequest(f)
	reply, err := extractTurn(t.Context(), f.s, req, req.Run)
	check(t, err)
	if reply.State != "completed" || reply.Accepted != 1 {
		t.Fatalf("extraction receipt: %+v", reply)
	}
	again, err := extractTurn(t.Context(), f.s, req, req.Run)
	check(t, err)
	if again != reply || calls.Load() != 1 || len(f.search("hiking")) != 0 {
		t.Fatalf("replayed extraction or disclosed inbox: %+v %d", again, calls.Load())
	}
	var proof string
	check(t, f.s.db.QueryRowContext(t.Context(), `SELECT source_quote_hash FROM memory_candidates`).Scan(&proof))
	if proof != digest("I prefer hiking") {
		t.Fatalf("exact source was not attested: %q", proof)
	}
}

func TestExtractionRefusesSensitiveAndErasedSources(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.memory-source-text.derived-facts", "adr.memory-erase.no-resurrection")
	f := openMemory(t)
	calls := extractionFixture(t, f)
	req := extractionRequest(f)
	sensitive := req
	sensitive.Run, sensitive.Input = "sensitive", "password: fixture-must-stay-out"
	out, err := extractTurn(t.Context(), f.s, sensitive, sensitive.Run)
	check(t, err)
	testkit.Deny(t, "adr.memory-source-text.derived-facts", out.State == "refused" && calls.Load() == 0)
	_, err = f.s.db.ExecContext(t.Context(), `INSERT INTO memory_erasures(owner,space,run_hash,line_hash,operation) VALUES($1,$2,$3,$4,$5)`,
		f.scope.Owner, f.scope.Space, digest(req.Run), digest("I prefer hiking"), digest("erased"))
	check(t, err)
	out, err = extractTurn(t.Context(), f.s, req, req.Run)
	check(t, err)
	testkit.Deny(t, "adr.memory-erase.no-resurrection", out.State == "refused" && calls.Load() == 0)
}

func extractionFixture(t *testing.T, f memoryFixture) *atomic.Int32 {
	t.Helper()
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		content := `[{"path":"preferences.md","summary":"Preferences","line":"Prefers hiking.","quote":"I prefer hiking"}]`
		httpapi.WriteJSON(w, map[string]any{"response": map[string]any{"choices": []map[string]any{{"message": map[string]string{"content": content}}}}})
	}))
	t.Cleanup(model.Close)
	f.s.modelURL = model.URL
	return &calls
}

func extractionRequest(f memoryFixture) mv1.ExtractReq {
	limits := fixtureLimits
	limits.ExtractTokens = 128
	return mv1.ExtractReq{Scope: f.scope, Job: "job", Run: "source-run", ModelToken: "test-model-token", Limits: limits,
		Input: "I prefer hiking. " + strings.Repeat("Do the current task. ", 3)}
}
