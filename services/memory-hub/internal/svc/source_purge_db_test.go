//go:build hhubdb

package svc

import (
	"strings"
	"testing"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestPurgeByRunErasesItsEditedDescendant(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.memory-erase.no-resurrection")
	f := openMemory(t)
	original := sourceFact(t, f, "create", "chat-a", "Topaz is preferred.")
	sourceFact(t, f, "separate", "chat-a", "Keep this topaz note.")
	f.publish(f.stage("modify", mv1.Change{Kind: mv1.Replace, Entry: original.Entry, Text: "Topaz is always selected."}))
	draft := preparePurgeFixture(t, f, "run:create")
	before := f.search("topaz")
	if len(before) != 2 || !strings.Contains(draft.Before, "Topaz is always selected.") || strings.Contains(draft.Before, "Keep this topaz note.") {
		t.Fatalf("unexpected scope of exact-byte approval: %+v", draft)
	}
	applyPurgeFixture(t, f, draft)
	got := f.search("topaz")
	testkit.Deny(t, "adr.memory-erase.no-resurrection", len(got) == 1 && got[0].Text == "Keep this topaz note.")
	if erased, err := erasedRun(t.Context(), f.s.db, mv1.ExtractReq{Scope: f.scope, Run: "create"}); err != nil || !erased {
		t.Fatalf("original source survived erasure: erased=%v err=%v", erased, err)
	}
}

func TestPurgeConversationDeniesLaterCaptureFromItsSource(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.memory-erase.no-resurrection")
	f := openMemory(t)
	sourceFact(t, f, "first", "chat-a", "Pearl mornings.")
	sourceFact(t, f, "second", "chat-a", "Pearl afternoons.")
	sourceFact(t, f, "third", "chat-b", "Pearl weekends.")
	applyPurgeFixture(t, f, preparePurgeFixture(t, f, "conversation:chat-a"))
	req := mv1.RememberReq{Scope: f.scope, Job: "retry", Run: "retry", Origin: "chat-a", Path: "profile.md",
		Line: "Pearl mornings.", UserTurn: true, Limits: fixtureLimits}
	_, err := f.s.remember(t.Context(), req, "retry")
	got := f.search("pearl")
	testkit.Deny(t, "adr.memory-erase.no-resurrection", herrors.CodeOf(err) == herrors.CodeForbidden && len(got) == 1 && got[0].Text == "Pearl weekends.")
}

func sourceFact(t *testing.T, f memoryFixture, run, origin, text string) mv1.PublishResp {
	t.Helper()
	res, err := f.s.remember(t.Context(), mv1.RememberReq{Scope: f.scope, Job: run, Run: run, Origin: origin,
		Path: "preferences.md", Summary: "Preferences", Line: text, UserTurn: true, Limits: fixtureLimits}, run)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func preparePurgeFixture(t *testing.T, f memoryFixture, source string) mv1.Proposal {
	t.Helper()
	draft, err := f.s.stageProposal(t.Context(), mv1.StageReq{Scope: f.scope, Job: "purge", Run: "purge",
		Change: mv1.Change{Kind: mv1.Purge, Source: source}}, source)
	if err != nil {
		t.Fatal(err)
	}
	return draft
}

func applyPurgeFixture(t *testing.T, f memoryFixture, draft mv1.Proposal) {
	t.Helper()
	f.publish(mv1.PublishReq{Scope: f.scope, Job: "purge", Proposal: draft.ID, Hash: draft.Hash, Approval: "confirm",
		StartBy: f.s.clock.Now().Add(mv1.StartWithin).Unix()})
}
