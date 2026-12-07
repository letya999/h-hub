package svc

import (
	"slices"
	"strings"
	"testing"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

func TestSkillRevisionIncludesNestedAssets(t *testing.T) {
	t.Parallel()
	a := skillTree{thv1.SkillFile: []byte(sampleSkill), "assets/images/icon.bin": {0xff, 0}}
	first := fixtureSkillRevision(t, a)
	a["assets/images/icon.bin"] = []byte{0xfe, 0}
	if fixtureSkillRevision(t, a) == first {
		t.Fatal("binary resource change kept the same revision")
	}
}

func fixtureSkillRevision(t *testing.T, tree skillTree) string {
	t.Helper()
	item, err := newStoredSkill("notes", "own", tree)
	if err != nil {
		t.Fatal(err)
	}
	return item.entry.Revision
}

func TestCredentialManifestRejectsPlatformSlot(t *testing.T) {
	t.Parallel()
	tree := skillTree{"scripts/render.py": []byte("print(1)"),
		"hhub.skill.yaml": []byte("scripts:\n  scripts/render.py:\n    credentials: [HHUB_PRIVATE]\n")}
	if _, err := thv1.SkillSlots(tree, "scripts/render.py"); err == nil {
		t.Fatal("platform credential slot accepted")
	}
}

func TestSkillDiffListsOnlyChangedFiles(t *testing.T) {
	t.Parallel()
	before := skillTree{"same.md": []byte("same"), "gone.md": []byte("old"), "changed.md": []byte("old")}
	after := skillTree{"same.md": []byte("same"), "changed.md": []byte("different"), "new.md": []byte("new")}
	if got := thv1.DiffSkillFiles(before, after); !slices.Equal(got, []string{"changed.md", "gone.md", "new.md"}) {
		t.Fatalf("changed files = %v", got)
	}
}

func TestHarnessMetadataAdapterPreservesPackageDocument(t *testing.T) {
	t.Parallel()
	doc := strings.Replace(sampleSkill, "  version: \"1.0\"", "  hermes:\n    tags: [notes, weekly]", 1)
	original := []byte(doc)
	tree := skillTree{thv1.SkillFile: original}
	item, err := newStoredSkill("notes", "harness-bundled", tree)
	if err != nil {
		t.Fatal(err)
	}
	if string(item.tree[thv1.SkillFile]) != doc {
		t.Fatal("vendor package was rewritten")
	}
}
