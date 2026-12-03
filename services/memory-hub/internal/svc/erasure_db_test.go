//go:build hhubdb

package svc

import (
	"errors"
	"os"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	"github.com/letya999/h-hub/shared/clock"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestForgetRemovesGitObjectsAndDerivedText(t *testing.T) {
	t.Parallel()
	f := openMemory(t)
	req := mv1.RememberReq{Scope: f.scope, Job: "job", Run: "original-run", Path: "preferences.md",
		Line: "Citrine is forgotten.", Summary: "Preferences", UserTurn: true, Limits: fixtureLimits}
	first, err := f.s.remember(t.Context(), req, "first")
	check(t, err)
	other := req
	other.Line = "Violet is retained."
	_, err = f.s.remember(t.Context(), other, "second")
	check(t, err)
	old, err := f.s.vault.currentVaultHead(f.scope)
	check(t, err)
	f.publish(f.stage("forget", mv1.Change{Kind: mv1.Forget, Entry: first.Entry}))
	assertErased(t, f, old)
	_, err = f.s.remember(t.Context(), req, "another-extraction")
	testkit.Deny(t, "adr.memory-erase.no-resurrection", herrors.CodeOf(err) == herrors.CodeForbidden)
	_, err = f.s.remember(t.Context(), req, "first")
	if herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("erased receipt replay returned %v", err)
	}
}

func TestForgetRecoversInterruptedRepositorySwap(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.memory-erase.no-resurrection")
	f := openMemory(t)
	first := f.publish(f.stage("first", mv1.Change{Kind: mv1.Add, Text: "Citrine was here."}))
	f.publish(f.stage("second", mv1.Change{Kind: mv1.Add, Text: "Violet is retained."}))
	old, err := f.s.vault.currentVaultHead(f.scope)
	check(t, err)
	req := f.stage("forget", mv1.Change{Kind: mv1.Forget, Entry: first.Entry})
	p := reserveDraft(f, req)
	interruptVaultSwap(t, f, p)
	f.s.clock.(*clock.Fake).Advance(mv1.PublicationWindow)
	restarted, err := Open(t.Context(), f.s.db, f.s.vault.root, f.s.clock, "")
	check(t, err)
	f.s = restarted
	check(t, restarted.Rebuild(t.Context()))
	if reply := f.publish(req); reply.Revision != p.ID {
		t.Fatalf("unexpected erasure receipt: %+v", reply)
	}
	assertErased(t, f, old)
}

func interruptVaultSwap(t *testing.T, f memoryFixture, p proposal) {
	t.Helper()
	storage := &f.s.vault
	at := f.s.clock.Now()
	head, err := storage.writeVaultRevision(p, at, "")
	check(t, err)
	swap := erasureSwap(p.Scope)
	files, _, err := storage.compactSnapshot(swap.live, head)
	check(t, err)
	check(t, storage.prepareReplacement(swap.next, p.ID, files, at))
	check(t, storage.root.Rename(swap.live, swap.retiring))
}

func assertErased(t *testing.T, f memoryFixture, previous vaultHead) {
	t.Helper()
	swap := erasureSwap(f.scope)
	if _, err := f.s.vault.root.Lstat(swap.retiring); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retired repository remains: %v", err)
	}
	repo, err := openVault(f.s.vault.root, swap.live)
	check(t, err)
	t.Cleanup(func() { check(t, repo.Close()) })
	if _, err := repo.repo.CommitObject(plumbing.NewHash(previous.Commit)); !errors.Is(err, plumbing.ErrObjectNotFound) {
		t.Fatalf("retired commit still resolves: %v", err)
	}
	var terms int
	check(t, f.s.db.QueryRowContext(t.Context(), `SELECT count(*) FROM memory_terms WHERE term='citrine'`).Scan(&terms))
	if terms != 0 || len(f.search("citrine")) != 0 || len(f.search("violet")) != 1 {
		t.Fatalf("expected only the retained fact, found %d retired terms", terms)
	}
}
