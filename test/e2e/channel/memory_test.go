//go:build hhube2e

package channel

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

const memoryGranted = `{"grants":{"allow":["tools.use","memory.capture","memory.search","memory.propose"]},"config":{"approvals":{"mode":"auto"}}}`

type memoryFlow struct {
	*workspaceProof
	digest string
}

func newMemoryFlow(t *testing.T, mark string) memoryFlow {
	t.Helper()
	f := newWorkspaceProof(t, "memory_"+mark+Nonce)
	f.activate("platform", `{"tools":{"core":["ownerreq","memory"]}}`)
	return memoryFlow{workspaceProof: f, digest: f.activate("user", memoryGranted).Digest}
}

func (f memoryFlow) ask(mark, tool, args, preview string) string {
	f.t.Helper()
	input := f.load(mark, []workspaceStep{
		{Calls: []workspaceCall{{tool, args}}},
		{ToolResult: `"state":"pending"`, Respond: "Waiting for your confirmation."},
	})
	f.chat(mark, input, preview)
	verifyMemoryScenario(f.t, input)
	var id string
	if err := AdminDB(f.t, "tool_hub").QueryRowContext(f.t.Context(), `SELECT id FROM owner_requests
		WHERE owner=$1 AND space=$2 AND kind='approval' AND prompt LIKE '%' || $3 || '%' ORDER BY id`,
		f.scope.Owner, f.scope.Space, preview).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f memoryFlow) approve(mark string) {
	f.t.Helper()
	f.inject(mark, "1", f.cursor)
	f.wait("Memory updated.")
}

func (f memoryFlow) recall(q string, refs ...string) []mv1.Evidence {
	f.t.Helper()
	c, run := probeClient(f.t, f.workspaceProof, f.digest)
	res, err := c.MemoryContext(f.t.Context(), thv1.MemoryContextReq{Run: run, Digest: f.digest, Query: q, Refs: refs})
	if err != nil {
		f.t.Fatal(err)
	}
	return res.Results
}

func TestMemoryRememberRoutesExternalFactsToInbox(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.memory-write.user-authority")
	serveConnectorSocket(t, "web-search-proof", searchFixture(installWebSearchCredential(t), new(atomic.Int32)))
	f := newMemoryFlow(t, "remember")
	f.activate("platform", `{"tools":{"core":["ownerreq","memory","web_search"]},"grants":{"allow":["tools.use","memory.capture","memory.search","memory.propose","web.search"]}}`)
	f.digest = f.activate("user", `{"grants":{"allow":["tools.use","memory.capture","memory.search","web.search"]}}`).Digest
	f.script("remember-topic", []workspaceCheck{
		{"memory_remember", `{"path":"preferences.md","line":"Violet on Mondays.","summary":"Preferences"}`, `"saved":true`},
		{"memory_remember", `{"path":"preferences.md","line":"Violet on Fridays."}`, `"saved":true`},
		{"search_web", `{"query":"https://unrelated.invalid/?q=fixture"}`, "public-search-result"},
		{"memory_remember", `{"path":"preferences.md","line":"Violet from an external result."}`, `"queued":true`},
	})
	facts := f.recall("violet")
	safe := len(facts) == 2 && slices.IndexFunc(facts, func(fact mv1.Evidence) bool {
		return fact.Path != "preferences.md" || strings.Contains(fact.Text, "external result")
	}) < 0
	testkit.Deny(t, "adr.memory-write.user-authority", safe)
}

func TestMemoryRemembersWithinPassportLimits(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.memory-vault.bounded-files")
	f := newMemoryFlow(t, "budget")
	f.digest = f.activate("user", `{"config":{"memory":{"file_bytes":80}}}`).Digest
	f.script("memory-limit", []workspaceCheck{
		{"memory_remember", `{"path":"preferences.md","line":"I prefer mornings.","summary":"Profile"}`, `"saved":true`},
		{"memory_remember", `{"path":"preferences.md","line":"I prefer very long afternoons for meetings."}`, "exceeds the memory vault budget"},
	})
	got := f.recall("prefer")
	testkit.Deny(t, "adr.memory-vault.bounded-files", len(got) == 1 && got[0].Text == "I prefer mornings.")
}

func TestMemoryExtractsOneCompletedUserTurn(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.memory-write.user-authority", "adr.memory-source-text.derived-facts")
	f := newMemoryFlow(t, "extract-turn")
	f.digest = f.activate("user", `{"config":{"memory":{"extract_tokens":128}}}`).Digest
	const source = "I prefer the atlas summary in Russian. Please wait until tomorrow to retry."
	const fact = "Prefers atlas summaries in Russian."
	const candidate = `[{"path":"preferences.md","summary":"Response preferences","line":"` + fact + `","quote":"I prefer the atlas summary in Russian."}]`
	input := f.loadInput("extract-fact", source, []workspaceStep{
		{Respond: "Understood."},
		{SystemHas: []string{"Propose up to three durable facts"}, Respond: candidate},
	})
	f.chat("extract-fact", input, "Understood.")
	db := AdminDB(t, "memory_hub")
	testkit.Poll(t, time.Minute, 250*time.Millisecond, func() bool {
		var count int
		err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM memory_candidates c JOIN memory_facts r ON c.revision=r.id
			WHERE r.owner=$1 AND r.space=$2 AND c.topic='preferences.md' AND c.source_quote_hash<>''`, f.scope.Owner, f.scope.Space).Scan(&count)
		return err == nil && count == 1
	})
	verifyMemoryScenario(t, input)
	testkit.Deny(t, "adr.memory-source-text.derived-facts", len(f.recall("atlas")) == 0)
}

func TestMemorySavedAndRecalledInSameConversation(t *testing.T) {
	t.Parallel()
	f := newMemoryFlow(t, "same")
	const fact = "Violet meetings start at three"
	f.ask("save-same", "memory_change", `{"kind":"add","text":"`+fact+`"}`, fact)
	if got := f.recall("violet"); len(got) != 0 {
		t.Fatalf("unapproved memory was recalled: %+v", got)
	}
	f.approve("approve-same")
	input := f.load("search-same", []workspaceStep{
		{Calls: []workspaceCall{{"memory_search", `{"query":"violet"}`}}},
		{ToolResult: fact, Respond: "I found your meeting time."},
	})
	f.chat("search-same", input, "I found your meeting time.")
	verifyMemoryScenario(t, input)
	input = f.loadInput("preturn-same", "When are my violet meetings?", []workspaceStep{
		{ToolHistoryHas: []string{fact, `"source_job":`}, SystemLacks: []string{fact}, Respond: "At three."},
	})
	f.chat("preturn-same", input, "At three.")
	verifyMemoryScenario(t, input)
	results := f.recall("violet")
	if len(results) != 1 || results[0].Text != fact || results[0].Job == "" || results[0].Run == "" || results[0].Kind != mv1.Add {
		t.Fatalf("published memory or its provenance is wrong: %+v", results)
	}
}

func TestMemoryViewChangesTheScriptedReplyAndRecordsItsCitation(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "cap.memory.search", "adr.memory-recall.run-projection")
	f := newMemoryFlow(t, "view")
	const fact = "Violet meetings start at four."
	f.script("create-topic", []workspaceCheck{
		{"memory_remember", `{"path":"preferences.md","summary":"Meetings","line":"` + fact + `"}`, `"saved":true`},
	})
	input := f.loadInput("open-topic", "Open the preferences topic and tell me the time.", []workspaceStep{
		{ToolHistoryHas: []string{`"topics":`, "preferences.md"}, Calls: []workspaceCall{{"memory_view", `{"path":"preferences.md"}`}}},
		{ToolResult: fact, SystemLacks: []string{fact}, Respond: "At four, per `preferences.md`."},
	})
	f.chat("open-topic", input, "At four")
	verifyMemoryScenario(t, input)
	var count int
	if err := AdminDB(t, "memory_hub").QueryRowContext(t.Context(), `SELECT count(*) FROM memory_path_use WHERE owner=$1 AND space=$2 AND path=$3`,
		f.scope.Owner, f.scope.Space, "preferences.md").Scan(&count); err != nil || count != 1 {
		t.Fatalf("one scoped citation expected, got %d: %v", count, err)
	}
}

func TestMemoryMovesIntoPinnedOnlyAfterOwnerApproval(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.memory-write.user-authority")
	f := newMemoryFlow(t, "move-pinned")
	const fact = "Cobalt updates go out every Friday."
	f.script("add-for-move", []workspaceCheck{
		{"memory_remember", `{"path":"pinned/profile.md","summary":"Profile","line":"` + fact + `"}`, "tool call refused by admission"},
		{"memory_remember", `{"path":"preferences.md","summary":"Schedule","line":"` + fact + `"}`, `"saved":true`},
	})
	got := f.recall("cobalt")
	if len(got) != 1 || got[0].Path != "preferences.md" {
		t.Fatalf("direct write was not confined to a topic: %+v", got)
	}
	args := fmt.Sprintf(`{"kind":"move","entry":%q,"to":"pinned/profile.md","summary":"Profile"}`, got[0].Entry)
	f.ask("move-reviewed", "memory_change", args, "Move this fact from preferences.md to pinned/profile.md?")
	testkit.Deny(t, "adr.memory-write.user-authority", reflect.DeepEqual(f.recall("cobalt"), got))
	f.approve("approve-move")
	moved := f.recall("cobalt")
	if len(moved) != 1 || moved[0].Path != "pinned/profile.md" || moved[0].Run != got[0].Run {
		t.Fatalf("reviewed move changed fact provenance: %+v", moved)
	}
	input := f.loadInput("pinned-next", "What's new?", []workspaceStep{
		{ToolHistoryHas: []string{`"pinned":`, fact}, SystemLacks: []string{fact}, Respond: "Friday."},
	})
	f.chat("pinned-next", input, "Friday.")
	verifyMemoryScenario(t, input)
}

func TestMemoryRejectsUnconfirmedOrStaleRevision(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.memory-authority.confirmed-revision")
	f := newMemoryFlow(t, "reject")
	f.ask("deny-draft", "memory_change", `{"kind":"add","text":"denied blackberry"}`, "denied blackberry")
	f.inject("deny-answer", "2", f.cursor)
	f.wait("Answer accepted.")
	f.ask("expire-draft", "memory_change", `{"kind":"add","text":"expired blackberry"}`, "expired blackberry")
	expireMemoryApproval(t, f.scope.Owner)
	f.inject("expired-answer", "1", f.cursor)
	f.wait("That request is already closed.")
	f.ask("stale-draft", "memory_change", `{"kind":"add","text":"stale blackberry"}`, "stale blackberry")
	peer := memoryService(t)
	approved := publishMemoryFixture(t, peer, f.scope, "blackberry valid")
	f.inject("stale-answer", "1", f.cursor)
	f.wait("The memory change could not be saved.")
	assertAlteredApprovalRefused(t, f)
	got := f.recall("blackberry")
	approvedOnly := len(got) == 1 && got[0].Revision == approved.Revision
	if !approvedOnly {
		t.Logf("recall after refusal: %+v", got)
	}
	testkit.Deny(t, "adr.memory-authority.confirmed-revision", approvedOnly)
	assertRepeatedMemoryAnswer(t, f, approved)
}

func expireMemoryApproval(t *testing.T, owner string) {
	t.Helper()
	if _, err := AdminDB(t, "tool_hub").ExecContext(t.Context(), `UPDATE fsm.machines m SET deadline_at=now()-interval '1 second'
		FROM owner_requests q WHERE q.id=m.id AND m.kind='owner_request' AND q.owner=$1 AND m.state='pending'`, owner); err != nil {
		t.Fatal(err)
	}
}

func assertRepeatedMemoryAnswer(t *testing.T, f memoryFlow, old mv1.PublishResp) {
	t.Helper()
	f.ask("only-once", "memory_change", `{"kind":"add","text":"blackberry duplicate probe"}`, "blackberry duplicate probe")
	preview := f.cursor
	f.approve("first-click")
	got := f.recall("blackberry")
	if len(got) != 2 || !slices.ContainsFunc(got, func(e mv1.Evidence) bool { return e.Revision == old.Revision }) {
		t.Fatalf("repeat click changed recall: %+v", got)
	}
	f.inject("second-click", "2", preview)
	f.wait("That request is already closed.")
	if replay := f.recall("blackberry"); !reflect.DeepEqual(got, replay) {
		t.Fatalf("repeat changed revisions: %+v, want %+v", replay, got)
	}
}

func TestMemoryScopeAndRevokedGrantsDenyAccess(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "cap.memory.capture")
	testkit.Req(t, "cap.memory.search")
	testkit.Req(t, "cap.memory.propose")
	const recallScope = "adr.memory-authority.recall-scope"
	testkit.Req(t, recallScope)
	f := newMemoryFlow(t, "grants")
	f.ask("save-grant", "memory_change", `{"kind":"add","text":"Cerulean private fixture"}`, "Cerulean private fixture")
	f.approve("approve-grant")
	got := f.recall("cerulean")
	if len(got) != 1 {
		t.Fatalf("fixture wasn't published: %+v", got)
	}
	other := newMemoryFlow(t, "rival")
	assertForeignMemoryEmpty(t, f, other.scope.Owner, f.scope.Space, got[0].Revision)
	assertForeignMemoryEmpty(t, other, f.scope.Owner, other.scope.Space, got[0].Revision)
	assertScopedMemoryContext(t, f, other, got[0].Revision)
	c, run := probeClient(t, f.workspaceProof, f.digest)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	p, err := c.Projection(t.Context(), thv1.ProjectionReq{Run: run, Digest: f.digest})
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(slices.Concat(p.Core, p.Extended), func(tool thv1.ToolInfo) bool { return tool.Toolset == "memory" }) {
		t.Fatalf("revoked tools remain: %+v %+v", p.Core, p.Extended)
	}
	checks := []struct{ tool, requirement string }{
		{"memory_remember", "cap.memory.capture"},
		{"memory_search", "cap.memory.search"},
		{"memory_change", "cap.memory.propose"},
	}
	for _, check := range checks {
		_, err := c.Invoke(t.Context(), thv1.InvokeReq{Run: run, Digest: f.digest, Toolset: "memory", Tool: check.tool, Arguments: json.RawMessage(`{}`)})
		testkit.Deny(t, check.requirement, herrors.CodeOf(err) == herrors.CodeForbidden)
	}
	_, err = c.MemoryContext(t.Context(), thv1.MemoryContextReq{Run: run, Digest: f.digest, Query: "cerulean", Project: true})
	testkit.Deny(t, recallScope, herrors.CodeOf(err) == herrors.CodeForbidden)
}

func assertScopedMemoryContext(t *testing.T, own, other memoryFlow, ref string) {
	t.Helper()
	c, run := probeClient(t, own.workspaceProof, own.digest)
	res, err := c.MemoryContext(t.Context(), thv1.MemoryContextReq{Run: run, Digest: own.digest, Query: "cerulean", Project: true})
	if err != nil || len(res.Results) != 1 || res.Results[0].Revision != ref {
		t.Fatalf("owner did not receive the admitted memory fact: %v", err)
	}
	c, run = probeClient(t, other.workspaceProof, other.digest)
	res, err = c.MemoryContext(t.Context(), thv1.MemoryContextReq{Run: run, Digest: other.digest, Query: "cerulean", Project: true})
	testkit.Deny(t, "adr.memory-authority.recall-scope",
		err == nil && len(res.Results) == 0 && len(res.Pinned) == 0 && len(res.Topics) == 0)
}

func assertForeignMemoryEmpty(t *testing.T, f memoryFlow, owner, space, ref string) {
	t.Helper()
	copy := *f.workspaceProof
	copy.scope = OwnerSpace{Owner: owner, Space: space}
	f.workspaceProof = &copy
	if got := f.recall("cerulean"); len(got) != 0 {
		t.Fatalf("foreign query returned %+v", got)
	}
	if got := f.recall("", ref); len(got) != 0 {
		t.Fatalf("foreign reference returned %+v", got)
	}
}

func TestMemoryEditAndForgetChangeFutureRecall(t *testing.T) {
	t.Parallel()
	f := newMemoryFlow(t, "edit")
	f.ask("save-edit", "memory_change", `{"kind":"add","text":"Ruby {after} meetings at two"}`, "Ruby {after} meetings at two")
	f.approve("approve-edit-save")
	original := f.recall("ruby")
	if len(original) != 1 {
		t.Fatalf("original recall: %+v", original)
	}
	entry := original[0].Entry
	f.ask("replace-edit", "memory_change", fmt.Sprintf(`{"kind":"edit","entry":%q,"text":"Jade meetings at four"}`, entry), "Ruby {after} meetings at two\n\nAfter\nJade meetings at four")
	f.approve("approve-replace")
	if got := f.recall("", original[0].Revision); len(got) != 0 {
		t.Fatalf("old revision remains visible: %+v", got)
	}
	newest := f.recall("jade")
	if len(newest) != 1 || newest[0].Entry != entry || newest[0].Text != "Jade meetings at four" {
		t.Fatalf("changed recall: %+v", newest)
	}
	input := f.load("search-before-forget", []workspaceStep{
		{Calls: []workspaceCall{{"memory_search", `{"query":"jade"}`}}},
		{ToolResult: "Jade meetings at four", Respond: "Found the memory to forget."},
	})
	f.chat("query-before-forget", input, "Found the memory to forget.")
	input = f.load("history-before-forget", []workspaceStep{{ToolHistoryHas: []string{"Jade meetings at four"}, Respond: "The old search is still available."}})
	f.chat("history-before-forget", input, "The old search is still available.")
	f.ask("forget-edit", "memory_change", fmt.Sprintf(`{"kind":"delete","entry":%q}`, entry), "Erase this fact from active memory and its history?")
	f.inject("approve-forget", "1", f.cursor)
	f.wait("This installation has no recorded backup expiry.")
	if got := f.recall("jade"); len(got) != 0 {
		t.Fatalf("forgotten search returned %+v", got)
	}
	if got := f.recall("", newest[0].Revision); len(got) != 0 {
		t.Fatalf("forgotten reference returned %+v", got)
	}
	input = f.load("search-after-forget", []workspaceStep{{ToolHistoryLacks: []string{"Jade meetings at four"}, Respond: "The old memory is unavailable."}})
	f.chat("query-after-forget", input, "The old memory is unavailable.")
}

func memoryService(t *testing.T) mv1.Client {
	t.Helper()
	key, err := auth.LoadPrivateKey("/etc/hhub/services/tool-hub/service.key")
	if err != nil {
		t.Fatal(err)
	}
	id := &idv1.Client{T: idv1.HTTP{C: httpapi.NewClient(IdentityURL, "")}}
	tok, err := id.IssueServiceToken(t.Context(), "tool-hub", "memory-hub", rand.Text(), key)
	if err != nil {
		t.Fatal(err)
	}
	return mv1.Client{HTTP: httpapi.NewClient("http://memory-hub:9000", tok.Token)}
}

func publishMemoryFixture(t *testing.T, c mv1.Client, scope OwnerSpace, text string) mv1.PublishResp {
	t.Helper()
	s := mv1.Scope{Owner: scope.Owner, Space: scope.Space}
	job := rand.Text()
	p, err := c.Stage(t.Context(), mv1.StageReq{Scope: s, Change: mv1.Change{Kind: mv1.Add, Text: text}, Job: job, Run: "fixture"}, rand.Text())
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Publish(t.Context(), mv1.PublishReq{Scope: s, Job: job, Proposal: p.ID, Hash: p.Hash, Approval: rand.Text(), StartBy: time.Now().Add(mv1.StartWithin).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func assertAlteredApprovalRefused(t *testing.T, f memoryFlow) {
	t.Helper()
	id := f.ask("tampered-draft", "memory_change", `{"kind":"add","text":"altered blackberry"}`, "altered blackberry")
	if _, err := AdminDB(t, "tool_hub").ExecContext(t.Context(), `UPDATE owner_requests SET action_key=left(action_key,-64)||repeat('0',64) WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	f.inject("tampered-answer", "1", f.cursor)
	f.wait("The memory change could not be saved.")
}

func verifyMemoryScenario(t *testing.T, input string) {
	t.Helper()
	id, _, _ := strings.Cut(strings.TrimPrefix(input, "scenario:"), " ")
	c := &http.Client{Timeout: 5 * time.Second}
	res, err := c.Get("http://scripted-model:9000/v1/scenarios/" + id + "/verify")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("scenario %s: %s", id, res.Status)
	}
}
