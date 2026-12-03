//go:build hhubdb

package svc

import (
	"database/sql"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	"github.com/letya999/h-hub/shared/clock"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/store"
	"github.com/letya999/h-hub/shared/testkit"
)

type memoryFixture struct {
	t     *testing.T
	s     *Server
	scope mv1.Scope
}

func openMemory(t *testing.T) memoryFixture {
	t.Helper()
	db, _ := testkit.TempDatabase(t)
	vault, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := vault.Close(); err != nil {
			t.Error(err)
		}
	})
	s, err := Open(t.Context(), db, vault, clock.NewFake(time.Now()), "")
	if err != nil {
		t.Fatal(err)
	}
	return memoryFixture{t: t, s: s, scope: mv1.Scope{Owner: "owner", Space: "space"}}
}

func (f memoryFixture) stage(key string, change mv1.Change) mv1.PublishReq {
	f.t.Helper()
	p, err := f.s.stage(f.t.Context(), mv1.StageReq{Scope: f.scope, Change: change, Job: "job", Run: "run"}, key)
	if err != nil {
		f.t.Fatal(err)
	}
	return mv1.PublishReq{Scope: f.scope, Job: "job", Proposal: p.ID, Hash: p.Hash, Approval: key, StartBy: f.s.clock.Now().Add(mv1.StartWithin).Unix()}
}

func (f memoryFixture) publish(req mv1.PublishReq) mv1.PublishResp {
	f.t.Helper()
	res, err := f.s.publish(f.t.Context(), req, req.Approval)
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

func (f memoryFixture) search(query string) []mv1.Evidence {
	f.t.Helper()
	res, err := f.s.recall(f.t.Context(), mv1.RecallReq{Scope: f.scope, Query: query})
	if err != nil {
		f.t.Fatal(err)
	}
	return res.Results
}

func TestMemoryRejectsSensitiveIntake(t *testing.T) {
	t.Parallel()
	f := openMemory(t)
	for _, text := range []string{"password: local-canary-value", "cred://builtin/fixture", "Пароль = местная-метка"} {
		_, err := f.s.stage(t.Context(), mv1.StageReq{Scope: f.scope, Job: "job", Run: "run",
			Change: mv1.Change{Kind: mv1.Capture, Text: text}}, "sensitive")
		if herrors.CodeOf(err) != herrors.CodeForbidden {
			t.Fatalf("secret was not refused: %v", err)
		}
	}
	var staged, events int
	if err := f.s.db.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM memory_intents), (SELECT count(*) FROM fsm.history)`).Scan(&staged, &events); err != nil {
		t.Fatal(err)
	}
	if staged != 0 || events != 0 {
		t.Fatalf("refusal wrote %d drafts, %d events", staged, events)
	}
	files, err := os.ReadDir(f.s.vault.root.Name())
	if err != nil || len(files) != 0 {
		t.Fatalf("vault after refusal: %v %v", files, err)
	}
}

func TestMemoryPublicationRecoversAfterFileInstall(t *testing.T) {
	t.Parallel()
	t.Run("same bytes", func(t *testing.T) {
		t.Parallel()
		testkit.Req(t, "adr.memory-authority.replay-publication", "adr.memory-storage.atomic-head")
		f := openMemory(t)
		req := f.stage("save", mv1.Change{Kind: mv1.Capture, Text: "Встречи вечером"})
		p := reserveDraft(f, req)
		committed, err := f.s.vault.writeVaultRevision(p, f.s.clock.Now(), "")
		if err != nil {
			t.Fatal(err)
		}
		testkit.Deny(t, "adr.memory-storage.atomic-head", len(f.search("Встречи")) == 0)
		restarted, err := Open(t.Context(), f.s.db, f.s.vault.root, f.s.clock, "")
		if err != nil {
			t.Fatal(err)
		}
		f.s = restarted
		first := f.publish(req)
		if second := f.publish(req); second != first {
			t.Fatalf("duplicate receipt: %+v then %+v", first, second)
		}
		head, err := f.s.vault.currentVaultHead(f.scope)
		if err != nil {
			t.Fatal(err)
		}
		testkit.Deny(t, "adr.memory-authority.replay-publication", head == committed)
		got := f.search("встречи")
		if len(got) != 1 || got[0].Revision != first.Revision || got[0].Text != p.Text {
			t.Fatalf("recovered recall %+v", got)
		}
	})
	t.Run("deadline with no commit", func(t *testing.T) {
		t.Parallel()
		f := openMemory(t)
		req := f.stage("save", mv1.Change{Kind: mv1.Capture, Text: "confirmed candidate"})
		p := reserveDraft(f, req)
		f.s.clock.(*clock.Fake).Advance(mv1.PublicationWindow)
		for range 2 {
			if _, err := f.s.publish(t.Context(), req, req.Approval); !errors.Is(err, staleWrite) {
				t.Fatalf("expired write: %v", err)
			}
		}
		state, err := f.s.m.State(t.Context(), f.s.db, p.ID)
		if err != nil || state != "stale" || len(f.search("candidate")) != 0 {
			t.Fatalf("unexpected state %q %v", state, err)
		}
		f.publish(f.stage("next", mv1.Change{Kind: mv1.Add, Text: "new topic evidence"}))
	})
}

func reserveDraft(f memoryFixture, r mv1.PublishReq) proposal {
	f.t.Helper()
	p, err := store.Transaction(f.t.Context(), f.s.db, func(tx *sql.Tx) (proposal, error) { return f.s.reserve(f.t.Context(), tx, r) })
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func TestMemoryIndexRebuildPreservesRanking(t *testing.T) {
	t.Parallel()
	f := openMemory(t)
	top := f.publish(f.stage("top", mv1.Change{Kind: mv1.Capture, Text: "violet violet"}))
	last := f.publish(f.stage("last", mv1.Change{Kind: mv1.Capture, Text: "violet is one word amid a far longer description"}))
	other := f
	other.scope.Space = "other"
	other.publish(other.stage("isolated", mv1.Change{Kind: mv1.Capture, Text: "violet"}))
	assertMemoryRank(f, top, last)
	restarted, err := Open(t.Context(), f.s.db, f.s.vault.root, f.s.clock, "")
	check(t, err)
	f.s = restarted
	if err := f.s.Rebuild(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertMemoryRank(f, top, last)
	if err := f.s.vault.root.Rename(vaultName(f.scope), "removed-scope"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Rebuild(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing published file not refused: %v", err)
	}
}

func TestRecallRanksRussianAndEnglishMorphology(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.memory-recall.run-projection")
	f := openMemory(t)
	meeting := f.publish(f.stage("meeting", mv1.Change{Kind: mv1.Add, Text: "Встречи проходят вечером."}))
	workout := f.publish(f.stage("workout", mv1.Change{Kind: mv1.Add, Text: "Running helps focus."}))
	for query, want := range map[string]string{"встречами": meeting.Revision, "runs": workout.Revision} {
		if got := f.search(query); len(got) != 1 || got[0].Revision != want {
			t.Fatalf("query %q returned %+v", query, got)
		}
	}
	testkit.Deny(t, "adr.memory-recall.run-projection", len(f.search("the and и для")) == 0 && len(f.search("unrelated")) == 0)
}

func TestRecallGoldenBilingualTopOneAndThreshold(t *testing.T) {
	t.Parallel()
	f := openMemory(t)
	golden := []struct{ text, query string }{
		{"Archive архив вечерние встречи.", "встречами"},
		{"Archive архив morning runs.", "running"},
		{"Archive архив revised invoices.", "invoices"},
		{"Archive архив новые маршруты.", "маршрутом"},
		{"Archive архив green apples.", "apples"},
		{"Archive архив обычные отчёты.", "отчётами"},
		{"Archive архив late payments.", "payments"},
		{"Archive архив быстрые ответы.", "ответами"},
	}
	revisions := make(map[string]string, len(golden))
	for index, item := range golden {
		revisions[item.query] = f.publish(f.stage("golden-"+strconv.Itoa(index), mv1.Change{Kind: mv1.Add, Text: item.text})).Revision
	}
	for _, item := range golden {
		if got := f.search(item.query); len(got) < 1 || got[0].Revision != revisions[item.query] {
			t.Errorf("query %q missed the expected fact at rank 1: %+v", item.query, got)
		}
	}
	for _, common := range []string{"archive", "архив"} {
		if got := f.search(common); len(got) != 0 {
			t.Errorf("common term %q exceeded the relevance threshold: %+v", common, got)
		}
	}
}

func TestMemoryRecallFitsAnEscapedRecord(t *testing.T) {
	t.Parallel()
	f := openMemory(t)
	const term = "quartz"
	body := term + " " + strings.Repeat("<", mv1.MaxText-len(term)-1)
	written := f.publish(f.stage("escaped", mv1.Change{Kind: mv1.Capture, Text: body}))
	got := f.search(term)
	if len(got) != 1 || got[0].Revision != written.Revision || got[0].Text != body {
		t.Fatalf("bounded approved record disappeared: %+v", got)
	}
}

func TestMemoryCannotPublishAfterApprovalWindow(t *testing.T) {
	t.Parallel()
	f := openMemory(t)
	clk := f.s.clock.(*clock.Fake)
	expired := f.stage("late", mv1.Change{Kind: mv1.Capture, Text: "late approval fixture"})
	clk.Advance(mv1.StartWithin)
	if _, err := f.s.publish(t.Context(), expired, expired.Approval); herrors.CodeOf(err) != herrors.CodeConflict {
		t.Fatalf("late first publication: %v", err)
	}
	interrupted := f.stage("interrupted", mv1.Change{Kind: mv1.Capture, Text: "interrupted approval fixture"})
	p := reserveDraft(f, interrupted)
	if _, err := f.s.vault.writeVaultRevision(p, f.s.clock.Now(), ""); err != nil {
		t.Fatal(err)
	}
	clk.Advance(mv1.PublicationWindow)
	if got := f.publish(interrupted); got.Revision != p.ID {
		t.Fatalf("committed effect did not recover after its deadline: %+v", got)
	}
	if got := f.search("fixture"); len(got) != 1 || got[0].Revision != p.ID {
		t.Fatalf("only the committed effect should be visible: %+v", got)
	}
}

func assertMemoryRank(f memoryFixture, top, last mv1.PublishResp) {
	f.t.Helper()
	got := f.search("VIOLET")
	if len(got) != 2 || got[0].Revision != top.Revision || got[1].Revision != last.Revision {
		f.t.Fatalf("unexpected scoped ranking: %+v", got)
	}
}
