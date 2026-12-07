//go:build hhubdb

package svc

import (
	"reflect"
	"testing"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestRecallBindsOnceAndKeepsPinnedData(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.memory-recall.run-projection")
	f := openMemory(t)
	add := func(path, line, key string) mv1.PublishResp {
		return f.publish(f.stage(key, mv1.Change{Kind: mv1.Remember, Path: path, Text: line, Summary: "Profile"}))
	}
	const path = "preferences.md"
	add("pinned/profile.md", "Always use Russian.", "pin")
	add("inbox/candidates.md", "Potential violet fact.", "inbox")
	first := add(path, "Violet meetings are early.", "topic")
	req := mv1.RecallReq{Scope: f.scope, Run: "admitted", Query: "violet"}
	res := readRecall(t, f, req)
	if len(res.Pinned) != 1 || res.Pinned[0].Lines[0] != "Always use Russian." ||
		len(res.Topics) != 1 || res.Topics[0].Path != path || len(res.Results) != 1 || res.Results[0].Revision != first.Revision {
		t.Fatalf("projection did not separate pinned data, public topics and inbox: %+v", res)
	}
	add(path, "Citrine meetings are late.", "concurrent-edit")
	req.Query = "citrine"
	if got := readRecall(t, f, req); !reflect.DeepEqual(got, res) {
		t.Fatalf("retry reranked an admitted run: %+v", got)
	}
	view := readRecall(t, f, mv1.RecallReq{Scope: f.scope, Path: path}).View
	if view == nil || len(view.Lines) != 2 {
		t.Fatalf("view missed a committed fact: %+v", view)
	}
	f.publish(f.stage("erase-first", mv1.Change{Kind: mv1.Forget, Entry: first.Entry}))
	req.Query = ""
	got := readRecall(t, f, req)
	testkit.Deny(t, "adr.memory-recall.run-projection", len(got.Results) == 0 && readRecall(t, f, mv1.RecallReq{Scope: f.scope, Path: "inbox/candidates.md"}).View == nil)
}

func readRecall(t *testing.T, f memoryFixture, req mv1.RecallReq) mv1.RecallResp {
	t.Helper()
	res, err := f.s.recall(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}
