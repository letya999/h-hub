package svc

import (
	"testing"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestWorkspaceLayoutRejectsReservedWrites(t *testing.T) {
	t.Parallel()
	for _, target := range []string{"/config", "/inbox/archive", "/vault", "/skills"} {
		base, err := layerDocs("platform/layer")
		if err != nil {
			t.Fatal(err)
		}
		setLeaf(base, "workspace.layout.nodes", []sv1.WorkspaceNode{{Path: target, Mode: "rw"}})
		setLeaf(base, "workspace.writable", []string{target})
		if _, err := compileSet(layerSet{{role: "platform", docs: base}}); herrors.CodeOf(err) != herrors.CodeInvalid {
			t.Fatalf("reserved path became writable %s: %v", target, err)
		}
	}
}

func TestWorkspaceMountModesDriveExplain(t *testing.T) {
	t.Parallel()
	w := WorkspacePassport{Layout: WorkspaceLayout{Nodes: []sv1.WorkspaceNode{
		{Path: "/docs/inbox", Mode: "rw"},
		{Path: "/docs/out", Mode: "rw"},
	}}, Writable: []string{"/docs/out"}}
	plan := []thv1.WorkspaceMount{
		{Path: "/docs/inbox", Subpath: "workspaces/space-1/docs/inbox", ReadOnly: true},
		{Path: "/docs/out", Subpath: "workspaces/space-1/docs/out"},
	}
	mounts, err := acceptWorkspaceMounts("space-1", w.mountNodes(), plan, "projections")
	if err != nil || len(mounts) != 2 || [2]bool{mounts[0].ReadOnly, mounts[1].ReadOnly} != [2]bool{true, false} {
		t.Fatalf("unexpected workspace mounts: %+v, %v", mounts, err)
	}
	checkWorkspaceTree(t, w.tree())
}

func TestWorkspaceMountRejectsForeignOrWritableSkillProjection(t *testing.T) {
	t.Parallel()
	nodes := []sv1.WorkspaceNode{{Path: "/skills", Mode: "ro"}}
	m := thv1.WorkspaceMount{Path: "/skills", Subpath: "workspaces/space-owned/skills", ReadOnly: true}
	mounts, err := acceptWorkspaceMounts("space-owned", nodes, []thv1.WorkspaceMount{m}, "projections")
	if err != nil || len(mounts) != 1 || mounts[0].Volume != "projections" {
		t.Fatalf("skill projection plan: %+v, %v", mounts, err)
	}
	for _, invalid := range []thv1.WorkspaceMount{
		{Path: m.Path, Subpath: "workspaces/space-foreign/skills", ReadOnly: true},
		{Path: m.Path, Subpath: m.Subpath, ReadOnly: false},
	} {
		if _, err := acceptWorkspaceMounts("space-owned", nodes, []thv1.WorkspaceMount{invalid}, "projections"); err == nil {
			t.Fatalf("invalid skill mount accepted: %+v", invalid)
		}
	}
}

func checkWorkspaceTree(t *testing.T, branches []sv1.WorkspaceBranch) {
	t.Helper()
	if len(branches) != 1 || branches[0].Path != "/docs" || len(branches[0].Children) != 2 {
		t.Fatalf("unexpected explain tree: %+v", branches)
	}
	children := branches[0].Children
	if children[0].Mode != "ro" || children[1].Mode != "rw" {
		t.Fatalf("explain reported inconsistent modes: %+v", children)
	}
}
