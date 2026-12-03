//go:build hhubdb

package svc

import (
	"errors"
	"os"
	"testing"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
)

func TestMigrationKeepsOnlyCurrentPublishedFact(t *testing.T) {
	t.Parallel()
	f := openMemory(t)
	entry := digest("entry")
	before := "amber one"
	after := "amber two\nSpacing \"quoted\" and tabs\tunchanged"
	old := seedFlatFact(f, entry, before, mv1.Add)
	current := seedFlatFact(f, entry, after, mv1.Replace)
	forgotten := seedFlatFact(f, digest("forgotten"), "amber forgotten", mv1.Forget)
	for range 2 {
		if err := f.s.Rebuild(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	results := f.search("amber")
	if len(results) != 1 || results[0].Revision != current || results[0].Job != "origin-job" || results[0].Text != after {
		t.Fatalf("migrated evidence: %+v", results)
	}
	for _, id := range []string{old, current, forgotten} {
		if _, err := f.s.vault.root.Lstat(id + ".md"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("flat file remained after migration: %v", err)
		}
	}
	foreign := f
	foreign.scope.Owner = "other-owner"
	if got := foreign.search("amber"); len(got) != 0 {
		t.Fatalf("foreign owner read migrated memory: %+v", got)
	}
}

func seedFlatFact(f memoryFixture, entry, body, kind string) string {
	f.t.Helper()
	id := digest(body)
	_, err := f.s.db.ExecContext(f.t.Context(), `INSERT INTO memory_revisions(id,owner,space,entry,hash,job,run,kind,length)
		VALUES($1,$2,$3,$4,$5,'origin-job','origin-run',$6,5)`, id, f.scope.Owner, f.scope.Space, entry, digest(body), kind)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.s.vault.root.WriteFile(id+".md", []byte(body), 0600); err != nil {
		f.t.Fatal(err)
	}
	return id
}
