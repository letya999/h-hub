package svc

import (
	"archive/zip"
	"bytes"
	"context"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

const maxSkillWorkspaceArchive = thv1.MaxSkillTree + (256 << 10)

type skillWorkspaceReadReq struct {
	Space string
	Path  string
	Name  string
	Key   string
}

type skillWorkspaceReadResp struct {
	Archive []byte
	Files   map[string][]byte
}

type skillWorkspaceWriteReq struct {
	Space    string
	Filename string
	Key      string
	Archive  []byte
}

type skillWorkspaceWriteResp struct{}

func (w *workspaceStorage) skillWorkspaceRead(_ context.Context, r skillWorkspaceReadReq) (skillWorkspaceReadResp, error) {
	var out skillWorkspaceReadResp
	node, rel, err := workspaceSkillPath(r)
	if err != nil {
		return out, err
	}
	w.write.Lock()
	defer w.write.Unlock()
	root, err := w.openWorkspace(r.Space)
	if err != nil {
		return out, err
	}
	defer root.Close() //nolint:errcheck // workspace directory handle
	subtree, err := openWorkspaceNode(root, node)
	if err != nil {
		return out, err
	}
	defer subtree.Close() //nolint:errcheck // workspace directory handle
	return readWorkspaceSkillArtifact(subtree, rel)
}

func workspaceSkillPath(r skillWorkspaceReadReq) (string, string, error) {
	node, rel, ok := strings.Cut(r.Path, "/")
	if !ok || (node != "files" && node != "inbox") || !thv1.ValidSkillPath(rel) ||
		!thv1.ValidSkillName(r.Name) || !validWorkspaceKey(r.Key) {
		return "", "", fileRefusal("err.invalid-arg")
	}
	if !strings.HasSuffix(rel, ".zip") && path.Base(rel) != r.Name {
		return "", "", fileRefusal("err.skill-format")
	}
	return node, rel, nil
}

func readWorkspaceSkillArtifact(subtree *os.Root, rel string) (skillWorkspaceReadResp, error) {
	var out skillWorkspaceReadResp
	if err := refuseWorkspaceLinks(subtree, rel); err != nil {
		return out, err
	}
	info, err := subtree.Lstat(rel)
	if err != nil {
		return out, workspaceIO(err)
	}
	if info.IsDir() {
		directory, err := openWorkspaceNode(subtree, rel)
		if err != nil {
			return out, err
		}
		defer directory.Close() //nolint:errcheck // package directory handle
		out.Files, err = readSkillTree(directory, false)
		return out, err
	}
	if !strings.HasSuffix(rel, ".zip") || !info.Mode().IsRegular() {
		return out, fileRefusal("err.skill-format")
	}
	out.Archive, err = readWorkspaceSkillFile(subtree, rel, thv1.MaxSkillTree)
	return out, err
}

func readSkillTree(root *os.Root, revision bool) (map[string][]byte, error) {
	files := map[string][]byte{}
	var total int
	err := fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		if revision && name == skillRevisionMarker {
			return nil
		}
		if !validSkillTreeNode(name, entry, revision) {
			return fileRefusal("err.skill-format")
		}
		if entry.IsDir() {
			return nil
		}
		if len(files) >= thv1.MaxSkillFiles {
			return fileRefusal("err.skill-limit")
		}
		limit := min(thv1.MaxSkillFile, thv1.MaxSkillTree-total)
		raw, err := readBoundedWorkspaceFile(root, name, workspaceFileLimit{
			bytes: limit, formatKey: "err.skill-format", sizeKey: "err.skill-limit", singleLink: !revision,
		})
		if err != nil {
			return err
		}
		total += len(raw)
		files[name] = raw
		return nil
	})
	if err != nil {
		return nil, workspaceIO(err)
	}
	return files, nil
}

func validSkillTreeNode(name string, entry fs.DirEntry, revision bool) bool {
	return thv1.ValidSkillPath(name) && (revision || strings.Count(name, "/") <= 12) &&
		(entry.IsDir() || entry.Type().IsRegular())
}

func readWorkspaceSkillFile(root *os.Root, rel string, limit int) ([]byte, error) {
	return readBoundedWorkspaceFile(root, rel, workspaceFileLimit{
		bytes: limit, formatKey: "err.skill-format", sizeKey: "err.skill-limit", singleLink: true,
	})
}

func (w *workspaceStorage) skillWorkspaceWrite(_ context.Context, r skillWorkspaceWriteReq) (skillWorkspaceWriteResp, error) {
	var out skillWorkspaceWriteResp
	if !validWorkspaceKey(r.Key) || !validSkillExportFilename(r.Filename) {
		return out, fileRefusal("err.invalid-arg")
	}
	if len(r.Archive) > maxSkillWorkspaceArchive {
		return out, fileRefusal("err.skill-limit")
	}
	archive, err := zip.NewReader(bytes.NewReader(r.Archive), int64(len(r.Archive)))
	if err != nil {
		return out, fileRefusal("err.skill-format")
	}
	if len(archive.File) == 0 || len(archive.File) > thv1.MaxSkillFiles {
		return out, fileRefusal("err.skill-limit")
	}
	w.write.Lock()
	defer w.write.Unlock()
	root, err := w.openWorkspace(r.Space)
	if err != nil {
		return out, err
	}
	defer root.Close() //nolint:errcheck // workspace directory handle
	files, err := openWorkspaceNode(root, "files")
	if err != nil {
		return out, err
	}
	defer files.Close() //nolint:errcheck // workspace directory handle
	if err := refuseWorkspaceLinks(files, r.Filename); err != nil {
		return out, err
	}
	return out, atomicWorkspaceWrite(files, r.Filename, r.Archive, maxSkillWorkspaceArchive)
}

var skillExportName = regexp.MustCompile(`^([a-z0-9-]{1,64})-[a-f0-9]{12}\.zip$`)

func validSkillExportFilename(name string) bool {
	parts := skillExportName.FindStringSubmatch(name)
	return len(parts) == 2 && thv1.ValidSkillName(parts[1])
}
