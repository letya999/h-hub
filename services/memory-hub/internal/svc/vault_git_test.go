package svc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/letya999/h-hub/shared/testkit"
)

var testBudget = vaultBudget{File: 1024, Vault: 4096, Pinned: 128}

func TestCommitRecoversItsOperation(t *testing.T) {
	t.Parallel()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { check(t, root.Close()) })
	v, err := createVault(root, "scope")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { check(t, v.Close()) })
	const file = "people/anna.md"
	const doc = "---\nsummary: Schedule\n---\n- Meetings are in the evening.\n"
	check(t, os.Mkdir(filepath.Join(root.Name(), "scope", "people"), 0700))
	check(t, root.WriteFile("scope/people/anna.md", []byte("unconfirmed write"), 0600))
	op := vaultOperation{ID: "save", At: time.Now(), Edits: []vaultEdit{{Path: file, Body: doc}}}
	first, err := v.Apply(op, testBudget)
	if err != nil {
		t.Fatal(err)
	}
	retry, err := v.Apply(op, testBudget)
	if err != nil || first != retry || first.Operation != op.ID {
		t.Fatalf("retry produced a different commit: %+v %+v %v", first, retry, err)
	}
	got, err := v.Read(first, file, testBudget.File)
	if err != nil || got != doc {
		t.Fatalf("read committed document: %q %v", got, err)
	}
	op.ID = "outdated"
	if _, err := v.Apply(op, testBudget); !errors.Is(err, errVaultStale) {
		t.Fatalf("edit staged against a different blob: %v", err)
	}
}

func TestMemoryDocumentAndBudgets(t *testing.T) {
	t.Parallel()
	for _, invalid := range []string{"../foo.md", "pinned/A.md", "path/a/b.md", "pinned\\a.md"} {
		if validVaultPath(invalid) {
			t.Fatalf("accepted %q", invalid)
		}
	}
	doc := vaultDocument{Summary: "Тема", Lines: []string{"Разрешённый факт."}}
	raw, err := doc.Encode()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parseVaultFile(raw)
	if err != nil || parsed.Summary != doc.Summary || len(parsed.Lines) != 1 || parsed.Lines[0] != doc.Lines[0] {
		t.Fatalf("roundtrip: %+v %v", parsed, err)
	}
	for _, invalid := range []string{strings.Replace(raw, "Тема", "Тема\ntitle: nope", 1), raw + "injected\n", raw + "- \u2028\n"} {
		if _, err := parseVaultFile(invalid); !errors.Is(err, errVaultDocument) {
			t.Fatalf("accepted %q: %v", invalid, err)
		}
	}
	files := map[string]string{"pinned/a.md": raw, "pinned/b.md": raw, "pinned/c.md": raw}
	if err := testBudget.Check(files); !errors.Is(err, errVaultBudget) {
		t.Fatalf("pinned budget overflow: %v", err)
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestScopedVaultRefusesSymlinkInWorktree(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.memory-vault.bounded-files")
	root, err := os.OpenRoot(t.TempDir())
	check(t, err)
	t.Cleanup(func() { check(t, root.Close()) })
	v, err := createVault(root, "scope")
	check(t, err)
	check(t, v.Close())
	foreign := t.TempDir()
	check(t, root.Symlink(foreign, "scope/pinned"))
	_, err = openVault(root, "scope")
	testkit.Deny(t, "adr.memory-vault.bounded-files", errors.Is(err, errVaultDocument))
}
