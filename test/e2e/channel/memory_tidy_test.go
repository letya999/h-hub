//go:build hhube2e

package channel

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestMemoryTidyPromotesOnlyExactQuotesAndQueuesOneDigest(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.memory-write.user-authority")
	f := newMemoryFlow(t, "tidy")
	input := f.load("start-tidy", []workspaceStep{{Respond: "Ready for the memory check."}})
	f.chat("start-tidy", input, "Ready for the memory check.")
	verifyMemoryScenario(t, input)
	var conv string
	if err := AdminDB(t, "task_engine").QueryRowContext(t.Context(), `SELECT conversation FROM jobs WHERE owner=$1 AND space=$2 ORDER BY id LIMIT 1`,
		f.scope.Owner, f.scope.Space).Scan(&conv); err != nil {
		t.Fatal(err)
	}
	seedInbox(t, f, "literal", "I prefer amber notebooks.", "I prefer amber notebooks.")
	seedInbox(t, f, "candidate", "Prefers violet notebooks.", "These violet notebooks look nice.")
	expired := seedInbox(t, f, "expired", "Outdated notebook preference.", "Outdated notebook preference.")
	if _, err := AdminDB(t, "memory_hub").ExecContext(t.Context(), `UPDATE memory_facts SET expires_at=now()-interval '1 day' WHERE id=$1`, expired.Revision); err != nil {
		t.Fatal(err)
	}
	var report mv1.TidyReport
	out := HubctlExit(t, "memory", "tidy", f.scope.Owner, f.scope.Space, conv)
	if err := json.Unmarshal([]byte(out), &report); err != nil || report.Promoted != 1 || report.Expired != 1 ||
		report.Candidates != 1 || report.Request == "" {
		t.Fatalf("unexpected memory tidy result: %+v, %v", report, err)
	}
	f.wait("Prefers violet notebooks.")
	got := f.recall("notebooks")
	testkit.Deny(t, "adr.memory-write.user-authority", len(got) == 1 && got[0].Text == "I prefer amber notebooks." && got[0].Path == "preferences.md")
}

func TestMemoryPurgesOnlyTheConfirmedConversation(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.memory-erase.no-resurrection")
	f := newMemoryFlow(t, "purge-conversation")
	f.script("save-purge-origin", []workspaceCheck{
		{"memory_remember", `{"path":"preferences.md","summary":"Times","line":"Garnet meetings begin at three."}`, `"saved":true`},
		{"memory_remember", `{"path":"preferences.md","line":"Garnet notebooks are on the desk."}`, `"saved":true`},
	})
	got := f.recall("garnet")
	if len(got) != 2 || got[0].Origin == "" || got[0].Origin != got[1].Origin {
		t.Fatalf("missing authorized conversation provenance: %+v", got)
	}
	f.ask("purge-review", "memory_change", `{"kind":"purge","source":"conversation:current"}`, "Garnet meetings begin at three.")
	if len(f.recall("garnet")) != 2 {
		t.Fatal("unconfirmed source purge changed the vault")
	}
	f.inject("purge-approve", "1", f.cursor)
	f.wait("Source memory erased.")
	testkit.Deny(t, "adr.memory-erase.no-resurrection", len(f.recall("garnet")) == 0)
}

func seedInbox(t *testing.T, f memoryFlow, key, line, quote string) mv1.PublishResp {
	t.Helper()
	peer := memoryService(t)
	res, err := peer.Remember(t.Context(), mv1.RememberReq{
		Scope: mv1.Scope{Owner: f.scope.Owner, Space: f.scope.Space}, Job: "tidy-" + key, Run: "tidy-" + key,
		Path: "preferences.md", Summary: "Notebooks", UserTurn: true, Tainted: true, Line: line,
		Limits:    mv1.Limits{File: 1024, Vault: 4096, Pinned: 256, InboxDays: 3},
		Candidate: mv1.CandidateProof{Topic: "preferences.md", Summary: "Notebooks", QuoteHash: fmt.Sprintf("%x", sha256.Sum256([]byte(quote)))},
	}, key)
	if err != nil {
		t.Fatal(err)
	}
	return res
}
