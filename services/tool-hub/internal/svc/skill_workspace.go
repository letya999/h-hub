package svc

import (
	"archive/zip"
	"bytes"
	"context"
	"io/fs"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

func mountWorkspaceSkills(s *Server, mux *http.ServeMux, verifier httpapi.Verifier) {
	ops := thv1.SkillWorkspaceOps(thv1.SkillWorkspaceHandlers{
		Read: s.workspace.skillWorkspaceRead, Write: s.workspace.skillWorkspaceWrite,
	})
	for name, op := range ops {
		limit := httpapi.MaxBody
		if name == "SkillWorkspaceWrite" {
			limit = thv1.MaxSkillWorkspaceBody
		}
		mux.Handle("POST /v1/"+name, httpapi.HandleAuthLimit(verifier,
			func(w http.ResponseWriter, r *http.Request, _ httpapi.Principal) error {
				return s.opErr(w, r, name, op)
			}, limit))
	}
}

func (w *workspaceStorage) skillWorkspaceRead(_ context.Context, r thv1.SkillWorkspaceReadReq) (thv1.SkillWorkspaceReadResp, error) {
	var out thv1.SkillWorkspaceReadResp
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

func workspaceSkillPath(r thv1.SkillWorkspaceReadReq) (string, string, error) {
	node, rel, ok := strings.Cut(r.Path, "/")
	if !ok || (node != "files" && node != "inbox") || !sv1.ValidSkillPath(rel) ||
		!sv1.ValidSkillName(r.Name) || !validWorkspaceKey(r.Key) {
		return "", "", fileRefusal("err.invalid-arg")
	}
	if !strings.HasSuffix(rel, ".zip") && path.Base(rel) != r.Name {
		return "", "", fileRefusal("err.skill-format")
	}
	return node, rel, nil
}

func readWorkspaceSkillArtifact(subtree *os.Root, rel string) (thv1.SkillWorkspaceReadResp, error) {
	var out thv1.SkillWorkspaceReadResp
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
		out.Files, err = readWorkspaceSkillTree(directory)
		return out, err
	}
	if !strings.HasSuffix(rel, ".zip") || !info.Mode().IsRegular() {
		return out, fileRefusal("err.skill-format")
	}
	out.Archive, err = readWorkspaceSkillFile(subtree, rel, sv1.MaxSkillTree)
	return out, err
}

func readWorkspaceSkillTree(root *os.Root) (map[string][]byte, error) {
	files := map[string][]byte{}
	var total int
	err := fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		if !sv1.ValidSkillPath(name) || strings.Count(name, "/") > 12 || (!entry.IsDir() && !entry.Type().IsRegular()) {
			return fileRefusal("err.skill-format")
		}
		if entry.IsDir() {
			return nil
		}
		if len(files) >= sv1.MaxSkillFiles {
			return fileRefusal("err.skill-limit")
		}
		limit := min(sv1.MaxSkillFile, sv1.MaxSkillTree-total)
		raw, err := readWorkspaceSkillFile(root, name, limit)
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

func readWorkspaceSkillFile(root *os.Root, rel string, limit int) ([]byte, error) {
	return readBoundedWorkspaceFile(root, rel, workspaceFileLimit{
		bytes: limit, formatKey: "err.skill-format", sizeKey: "err.skill-limit", singleLink: true,
	})
}

func (w *workspaceStorage) skillWorkspaceWrite(_ context.Context, r thv1.SkillWorkspaceWriteReq) (thv1.SkillWorkspaceWriteResp, error) {
	var out thv1.SkillWorkspaceWriteResp
	if !validWorkspaceKey(r.Key) || !validSkillExportFilename(r.Filename) {
		return out, fileRefusal("err.invalid-arg")
	}
	if len(r.Archive) > thv1.MaxSkillWorkspaceArchive {
		return out, fileRefusal("err.skill-limit")
	}
	archive, err := zip.NewReader(bytes.NewReader(r.Archive), int64(len(r.Archive)))
	if err != nil {
		return out, fileRefusal("err.skill-format")
	}
	if len(archive.File) == 0 || len(archive.File) > sv1.MaxSkillFiles {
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
	return out, atomicWorkspaceWrite(files, r.Filename, r.Archive, thv1.MaxSkillWorkspaceArchive)
}

var skillExportName = regexp.MustCompile(`^([a-z0-9-]{1,64})-[a-f0-9]{12}\.zip$`)

func validSkillExportFilename(name string) bool {
	parts := skillExportName.FindStringSubmatch(name)
	return len(parts) == 2 && sv1.ValidSkillName(parts[1])
}
