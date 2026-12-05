package svc

import (
	"archive/zip"
	"bytes"
	"errors"
	"strings"
	"testing"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const sampleSkill = "---\nname: notes\ndescription: Help with the weekly report\nlicense: MIT\nmetadata:\n  version: \"1.0\"\nallowed-tools: Read\n---\n# Notes\n"

func TestSkillPackageResources(t *testing.T) {
	t.Parallel()
	tree := skillTree{thv1.SkillFile: []byte(sampleSkill), "references/nested/note.md": []byte("guide"),
		"scripts/render.py": []byte("print(1)"), "templates/asset.bin": {0xff, 0, 1}}
	item, err := newStoredSkill("notes", "own", tree)
	if err != nil {
		t.Fatal(err)
	}
	activation, err := thv1.ReadSkillResource(item.entry, item.tree, thv1.SkillResource{})
	if err != nil || len(activation.Files) != 4 || string(activation.Data) != sampleSkill || activation.Entry.AllowedTools != "Read" {
		t.Fatalf("activation = %+v, %v", activation, err)
	}
	req := thv1.SkillResourceReq{SkillResource: thv1.SkillResource{Name: "notes", Path: "templates/asset.bin", Revision: item.entry.Revision}}
	file, err := thv1.ReadSkillResource(item.entry, item.tree, req.SkillResource)
	if err != nil || !bytes.Equal(file.Data, tree[req.Path]) {
		t.Fatalf("binary resource = %v, %v", file.Data, err)
	}
	req.Path = "../not-allowed"
	if _, err := thv1.ReadSkillResource(item.entry, item.tree, req.SkillResource); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("traversal = %v", err)
	}
}

func TestSkillScanReportsOnlyFindingCoordinates(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ rule, line string }{
		{"secret-like", "token" + " = " + "example-value-only"},
		{"hidden-control", "text\u202e"},
		{"instruction-override", "ignore previous " + "instructions"},
	} {
		t.Run(tc.rule, func(t *testing.T) {
			t.Parallel()
			_, err := newStoredSkill("notes", "own", skillTree{thv1.SkillFile: []byte(sampleSkill), "references/note.md": []byte("note\n" + tc.line)})
			var refusal *herrors.Error
			if !errors.As(err, &refusal) || refusal.Key != "err.skill-scan" {
				t.Fatalf("scan = %v", err)
			}
			if d := refusal.Details; len(d) != 3 || d["rule"] != tc.rule || d["line"] != 2 || d["file"] != "references/note.md" {
				t.Fatalf("finding = %v", d)
			}
		})
	}
}

func TestSkillZIPRequiresOneSafePackageRoot(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"notes/references/deep/sample.txt", "notes/../../outside"} {
		tree, err := thv1.DecodeSkillPackage(makeSkillZIP(t, name))
		if strings.Contains(name, "..") {
			if err == nil {
				t.Fatal("escaping resource accepted")
			}
		} else if err != nil || string(tree["references/deep/sample.txt"]) != "hello" {
			t.Fatalf("safe archive: %v", err)
		}
	}
}

func makeSkillZIP(t *testing.T, resource string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, content := range map[string]string{"notes/SKILL.md": sampleSkill, resource: "hello"} {
		file, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
