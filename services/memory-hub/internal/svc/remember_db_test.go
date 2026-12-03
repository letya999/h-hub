//go:build hhubdb

package svc

import (
	"testing"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestRememberTwoFactsAndKeepExternalResultsOutOfRecall(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.memory-write.user-authority")
	f := openMemory(t)
	req := mv1.RememberReq{Scope: f.scope, Job: "job", Run: "user-turn", Path: "preferences.md",
		Line: "Prefer violet mornings.", Summary: "Schedule preferences", UserTurn: true}
	first, err := f.s.remember(t.Context(), req, "first")
	if err != nil {
		t.Fatal(err)
	}
	retry, err := f.s.remember(t.Context(), req, "first")
	if err != nil || retry != first {
		t.Fatalf("remember receipt changed: %+v %v", retry, err)
	}
	req.Summary, req.Line = "", "Prefer violet weekends."
	if _, err := f.s.remember(t.Context(), req, "second"); err != nil {
		t.Fatal(err)
	}
	req.Tainted, req.Line = true, "Prefer violet from an external tool."
	queued, err := f.s.remember(t.Context(), req, "external")
	if err != nil {
		t.Fatal(err)
	}
	got := f.search("violet")
	if len(got) != 2 || got[0].Path != req.Path || got[1].Path != req.Path {
		t.Fatalf("unexpected visible topic facts: %+v", got)
	}
	res, err := f.s.recall(t.Context(), mv1.RecallReq{Scope: f.scope, Refs: []string{queued.Revision}})
	if err != nil {
		t.Fatal(err)
	}
	testkit.Deny(t, "adr.memory-write.user-authority", len(res.Results) == 0)
}

func TestRememberRefusesUntrustedWriterAndPinnedInput(t *testing.T) {
	t.Parallel()
	f := openMemory(t)
	r := mv1.RememberReq{Scope: f.scope, Job: "job", Run: "system", Path: "preferences.md", Line: "Only from a human.", Summary: "Preferences"}
	_, err := f.s.remember(t.Context(), r, "system")
	testkit.Deny(t, "adr.memory-write.user-authority", herrors.CodeOf(err) == herrors.CodeForbidden)
	r.UserTurn, r.Path = true, "pinned/profile.md"
	_, err = f.s.remember(t.Context(), r, "pinned")
	testkit.Deny(t, "adr.memory-write.user-authority", herrors.CodeOf(err) == herrors.CodeForbidden)
}
