package svc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestWorkspaceOperationsRefuseUnauthorizedOrInvalidRequests(t *testing.T) {
	t.Parallel()
	dir, client := workspaceEndpoint(t, "PrepareWorkspace", "PurgeWorkspace")
	req := workspacePrepareRequest()
	for sub, code := range map[string]herrors.Code{
		"": herrors.CodeUnauthorized, "task-engine": herrors.CodeForbidden,
	} {
		foreign := thv1.Client{T: thv1.HTTP{C: client(sub)}}
		if _, err := foreign.PrepareWorkspace(t.Context(), req); herrors.CodeOf(err) != code {
			t.Fatalf("PrepareWorkspace as %q returned %v, want %s", sub, err, code)
		}
	}
	spawn := thv1.Client{T: thv1.HTTP{C: client("spawn-controller")}}
	for _, nodes := range [][]sv1.WorkspaceNode{
		{{Path: "/files/../outside", Mode: "rw"}},
		{{Path: "/files", Mode: "rw"}, {Path: "/files/child"}},
		{{Path: "/inbox", Mode: "rw"}},
		{{Path: "/skills/.hhub-private"}},
	} {
		invalid := req
		invalid.Nodes = nodes
		if _, err := spawn.PrepareWorkspace(t.Context(), invalid); herrors.CodeOf(err) != herrors.CodeInvalid {
			t.Fatalf("invalid nodes %v returned %v", nodes, err)
		}
	}
	req.Key = ""
	if _, err := spawn.PrepareWorkspace(t.Context(), req); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("missing idempotency key returned %v", err)
	}
	purge := thv1.PurgeWorkspaceReq{Space: "../outside", Key: "purge"}
	if err := spawn.PurgeWorkspace(t.Context(), purge); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("unscoped purge returned %v", err)
	}
	assertPathAbsent(t, filepath.Join(dir, sv1.WorkspaceSubtree))
}

func TestWorkspacePrepareRequiresPublishedTransfer(t *testing.T) {
	t.Parallel()
	dir, client := workspaceEndpoint(t, "PrepareWorkspace")
	spawn := thv1.Client{T: thv1.HTTP{C: client("spawn-controller")}}
	tree := filepath.Join(dir, sv1.WorkspaceSubtree)
	if err := os.Mkdir(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	req := workspacePrepareRequest()
	req.RequireTransfer = true
	if _, err := spawn.PrepareWorkspace(t.Context(), req); err == nil || herrors.CodeOf(err) != herrors.CodeUnavailable {
		t.Fatalf("partial transfer returned %v", err)
	}
	assertPathAbsent(t, filepath.Join(tree, req.Space))
	if err := os.WriteFile(filepath.Join(dir, ".hhub-workspace-migrated"), []byte("verified"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := spawn.PrepareWorkspace(t.Context(), req); err != nil {
		t.Fatalf("published transfer: %v", err)
	}
}

func TestWorkspaceMountRefusesAnotherSpacesSymlink(t *testing.T) {
	t.Parallel()
	dir, client := workspaceEndpoint(t, "PrepareWorkspace", "PurgeWorkspace")
	spawn := thv1.Client{T: thv1.HTTP{C: client("spawn-controller")}}
	spaces := filepath.Join(dir, sv1.WorkspaceSubtree)
	foreign := filepath.Join(spaces, "foreign", "files")
	owned := filepath.Join(spaces, "owned")
	for _, p := range []string{owned, foreign} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join("..", "foreign", "files"), filepath.Join(owned, "files")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("foreign", filepath.Join(spaces, "alias")); err != nil {
		t.Fatal(err)
	}
	req := workspacePrepareRequest()
	req.Space = "owned"
	if _, err := spawn.PrepareWorkspace(t.Context(), req); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("cross-space mount returned %v, want invalid", err)
	}
	purge := thv1.PurgeWorkspaceReq{Space: "alias", Key: "purge"}
	if err := spawn.PurgeWorkspace(t.Context(), purge); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("cross-space purge returned %v, want invalid", err)
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Fatalf("foreign workspace changed: %v", err)
	}
}

func workspacePrepareRequest() thv1.PrepareWorkspaceReq {
	return thv1.PrepareWorkspaceReq{Owner: "owner", Space: "space-1", Digest: "digest", Key: "prepare",
		Nodes: []sv1.WorkspaceNode{{Path: "/files", Mode: "rw"}}}
}

func assertPathAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no path %s, got %v", path, err)
	}
}
