package svc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestWorkspaceWriteRefusesUnsafePaths(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, path, reason string }{
		{"traversal", "files/../out", "err.workspace-path"},
		{"absolute", "/tmp/out", "err.workspace-absolute"},
		{"symlink", "files/link/out", "err.workspace-symlink"},
		{"reserved", "inbox/out", "err.workspace-read-only"},
		{"unlisted", "other/out", "err.workspace-outside"},
		{"size", "files/large", "err.workspace-size"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, files, nodes := fileWorkspace(t)
			if err := os.Symlink(t.TempDir(), filepath.Join(files, "link")); err != nil {
				t.Fatal(err)
			}
			text := "attempt"
			if tc.name == "size" {
				text = strings.Repeat("a", maxWorkspaceBytes+1)
			}
			_, err := s.runWorkspaceAction("space-1", nodes, workspaceRequest{Operation: "write",
				fileArguments: fileArguments{Path: tc.path, Text: text}})
			var rejected *herrors.Error
			if !errors.As(err, &rejected) || rejected.Key != tc.reason {
				t.Fatalf("write %q: got %v, want %s", tc.path, err, tc.reason)
			}
		})
	}
}

func TestWorkspaceWriteRollsBackFailedReplacement(t *testing.T) {
	t.Parallel()
	s, files, nodes := fileWorkspace(t)
	if err := os.Mkdir(filepath.Join(files, "target"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := s.runWorkspaceAction("space-1", nodes, workspaceRequest{Operation: "write",
		fileArguments: fileArguments{Path: "files/target", Text: "new"}})
	if err == nil {
		t.Fatal("replacing a directory succeeded")
	}
	entries, err := os.ReadDir(files)
	if err != nil || len(entries) != 1 || entries[0].Name() != "target" || !entries[0].IsDir() {
		t.Fatalf("failed write left unexpected files: %v %v", entries, err)
	}
}

func TestWorkspaceSerializesConcurrentEdits(t *testing.T) {
	t.Parallel()
	s, files, nodes := fileWorkspace(t)
	file := filepath.Join(files, "notes")
	if err := os.WriteFile(file, []byte("first second"), 0o600); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	result := make(chan error, 2)
	for _, before := range []string{"first", "second"} {
		go func() {
			<-start
			_, err := s.runWorkspaceAction("space-1", nodes, workspaceRequest{Operation: "edit",
				fileArguments: fileArguments{Path: "files/notes", Before: before, Text: strings.ToUpper(before)}})
			result <- err
		}()
	}
	close(start)
	var editErr error
	for range 2 {
		editErr = errors.Join(editErr, <-result)
	}
	if editErr != nil {
		t.Fatal(editErr)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "FIRST SECOND" {
		t.Fatalf("concurrent edits produced %q, err = %v", data, err)
	}
}

func TestWorkspaceReadPreservesExistingHardLinks(t *testing.T) {
	t.Parallel()
	s, files, nodes := fileWorkspace(t)
	original := filepath.Join(files, "original")
	if err := os.WriteFile(original, []byte("durable notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(original, filepath.Join(files, "linked")); err != nil {
		t.Fatal(err)
	}
	res, err := s.runWorkspaceAction("space-1", nodes, workspaceRequest{Operation: "read",
		fileArguments: fileArguments{Path: "files/linked"}})
	if err != nil || !res.OK || res.Text != "durable notes" {
		t.Fatalf("read existing hard link = %+v, err = %v", res, err)
	}
}

func fileWorkspace(t *testing.T) (*workspaceStorage, string, []sv1.WorkspaceNode) {
	t.Helper()
	dir := t.TempDir()
	base := filepath.Join(dir, sv1.WorkspaceSubtree, "space-1")
	nodes := []sv1.WorkspaceNode{{Path: "/files", Mode: "rw"}, {Path: "/inbox", Mode: "ro"}}
	for _, node := range nodes {
		if err := os.MkdirAll(filepath.Join(base, node.Path), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return &workspaceStorage{dir: dir}, filepath.Join(base, "files"), nodes
}
