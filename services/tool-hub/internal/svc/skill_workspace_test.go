package svc

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestSkillWorkspaceTransfersBoundedBinaryArtifacts(t *testing.T) {
	t.Parallel()
	files, spawn, _ := skillWorkspaceEndpoint(t)
	pkg := filepath.Join(files, "report")
	if err := os.Mkdir(pkg, 0o700); err != nil {
		t.Fatal(err)
	}
	part := bytes.Repeat([]byte{0, 0xff}, sv1.MaxSkillFile/2)
	for i := range sv1.MaxSkillTree / sv1.MaxSkillFile {
		if err := os.WriteFile(filepath.Join(pkg, "binary-"+strconv.Itoa(i)), part, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	req := thv1.SkillWorkspaceReadReq{Space: "space-1", Path: "files/report", Name: "report", Key: "read"}
	directory, err := spawn.SkillWorkspaceRead(t.Context(), req)
	if err != nil || directory.Archive != nil || len(directory.Files) != 8 || !bytes.Equal(directory.Files["binary-0"], part) {
		t.Fatalf("directory package transfer: %d files, archive %t, err=%v",
			len(directory.Files), directory.Archive != nil, err)
	}
	for _, count := range []int{3, 8} {
		assertSkillWorkspaceZIP(t, files, spawn, skillWorkspaceArchive(t, part, count), count == 3)
	}
}

func assertSkillWorkspaceZIP(t *testing.T, files string, spawn thv1.SkillWorkspaceClient, archive []byte, importable bool) {
	t.Helper()
	const name = "report-0123456789ab.zip"
	write := thv1.SkillWorkspaceWriteReq{Space: "space-1", Filename: name, Key: strconv.Itoa(len(archive)), Archive: archive}
	for range 2 {
		if _, err := spawn.SkillWorkspaceWrite(t.Context(), write); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := os.ReadFile(filepath.Join(files, name))
	if err != nil || !bytes.Equal(saved, archive) {
		t.Fatalf("archive export: %d bytes, err=%v", len(saved), err)
	}
	zipResult, err := spawn.SkillWorkspaceRead(t.Context(), thv1.SkillWorkspaceReadReq{
		Space: write.Space, Path: "files/" + name, Name: "report", Key: "read-zip",
	})
	if !importable {
		if herrors.CodeOf(err) != herrors.CodeInvalid {
			t.Fatalf("oversize archive import returned %v, want invalid", err)
		}
		return
	}
	if err != nil || !bytes.Equal(zipResult.Archive, archive) {
		t.Fatalf("archive import: %d bytes, err=%v", len(zipResult.Archive), err)
	}
}

func TestSkillWorkspaceRejectsUnscopedArtifacts(t *testing.T) {
	t.Parallel()
	files, spawn, foreign := skillWorkspaceEndpoint(t)
	archive := skillWorkspaceArchive(t, []byte("synthetic binary resource"), 1)
	if err := os.WriteFile(filepath.Join(files, "package.zip"), archive, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("package.zip", filepath.Join(files, "alias.zip")); err != nil {
		t.Fatal(err)
	}
	req := thv1.SkillWorkspaceReadReq{Space: "space-1", Path: "files/package.zip", Name: "report", Key: "read"}
	if _, err := foreign.SkillWorkspaceRead(t.Context(), req); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("non-spawn service returned %v, want forbidden", err)
	}
	for _, p := range []string{"files/alias.zip", "vault/package.zip", "files/../package.zip"} {
		req.Path = p
		if _, err := spawn.SkillWorkspaceRead(t.Context(), req); herrors.CodeOf(err) != herrors.CodeInvalid {
			t.Fatalf("artifact path %q returned %v, want invalid", p, err)
		}
	}
	req.Path, req.Space = "files/package.zip", "../space-1"
	if _, err := spawn.SkillWorkspaceRead(t.Context(), req); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("unscoped artifact read returned %v, want invalid", err)
	}
	write := thv1.SkillWorkspaceWriteReq{Space: "space-1", Filename: "unscoped.zip", Key: "write", Archive: archive}
	if _, err := spawn.SkillWorkspaceWrite(t.Context(), write); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("unversioned export returned %v, want invalid", err)
	}
	if _, err := os.Stat(filepath.Join(files, write.Filename)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused export left a file or failed to check absence: %v", err)
	}
}

func skillWorkspaceEndpoint(t *testing.T) (string, thv1.SkillWorkspaceClient, thv1.SkillWorkspaceClient) {
	t.Helper()
	dir, client := workspaceEndpoint(t, "SkillWorkspaceRead", "SkillWorkspaceWrite")
	files := filepath.Join(dir, sv1.WorkspaceSubtree, "space-1", "files")
	if err := os.MkdirAll(files, 0o700); err != nil {
		t.Fatal(err)
	}
	return files, thv1.SkillWorkspaceClient{C: client("spawn-controller")},
		thv1.SkillWorkspaceClient{C: client("task-engine")}
}

func skillWorkspaceArchive(t *testing.T, part []byte, count int) []byte {
	t.Helper()
	var archive bytes.Buffer
	w := zip.NewWriter(&archive)
	for n := range count {
		dst, err := w.CreateHeader(&zip.FileHeader{Name: "report/file-" + strconv.Itoa(n), Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := dst.Write(part); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}
