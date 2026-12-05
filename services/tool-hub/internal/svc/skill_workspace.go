package svc

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/workspacefs"
)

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
	subtree, err := workspacefs.OpenNode(root, node)
	if err != nil {
		return out, fmt.Errorf("open workspace skill directory: %w", err)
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
	if err := workspacefs.RefuseLinks(subtree, rel); err != nil {
		return out, fmt.Errorf("check workspace skill path: %w", err)
	}
	info, err := subtree.Lstat(rel)
	if err != nil {
		return out, fmt.Errorf("inspect workspace skill: %w", workspacefs.IOError(err))
	}
	if info.IsDir() {
		directory, err := workspacefs.OpenNode(subtree, rel)
		if err != nil {
			return out, fmt.Errorf("open workspace skill artifact: %w", err)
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
		raw, err := workspacefs.ReadBoundedFile(root, name, workspacefs.FileLimit{
			Bytes: limit, FormatKey: "err.skill-format", SizeKey: "err.skill-limit", SingleLink: !revision,
		})
		if err != nil {
			return fmt.Errorf("read workspace skill file: %w", err)
		}
		total += len(raw)
		files[name] = raw
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read workspace skill tree: %w", workspacefs.IOError(err))
	}
	return files, nil
}

func validSkillTreeNode(name string, entry fs.DirEntry, revision bool) bool {
	return thv1.ValidSkillPath(name) && (revision || strings.Count(name, "/") <= 12) &&
		(entry.IsDir() || entry.Type().IsRegular())
}

func readWorkspaceSkillFile(root *os.Root, rel string, limit int) ([]byte, error) {
	return workspacefs.ReadBoundedFile(root, rel, workspacefs.FileLimit{ //nolint:wrapcheck // preserve the read size and format refusals
		Bytes: limit, FormatKey: "err.skill-format", SizeKey: "err.skill-limit", SingleLink: true,
	})
}

func (w *workspaceStorage) skillWorkspaceWrite(_ context.Context, r skillWorkspaceWriteReq) (skillWorkspaceWriteResp, error) {
	var out skillWorkspaceWriteResp
	if !validWorkspaceKey(r.Key) {
		return out, fileRefusal("err.invalid-arg")
	}
	if err := thv1.ValidateSkillExport(r.Filename, r.Archive); err != nil {
		return out, fmt.Errorf("validate workspace skill export: %w", err)
	}
	w.write.Lock()
	defer w.write.Unlock()
	root, err := w.openWorkspace(r.Space)
	if err != nil {
		return out, err
	}
	defer root.Close() //nolint:errcheck // workspace directory handle
	files, err := workspacefs.OpenNode(root, "files")
	if err != nil {
		return out, fmt.Errorf("open skill export directory: %w", err)
	}
	defer files.Close() //nolint:errcheck // workspace directory handle
	if err := workspacefs.RefuseLinks(files, r.Filename); err != nil {
		return out, fmt.Errorf("check skill export path: %w", err)
	}
	if err := workspacefs.AtomicWrite(files, r.Filename, r.Archive, thv1.MaxSkillWorkspaceArchive); err != nil {
		return out, fmt.Errorf("write workspace skill export: %w", err)
	}
	return out, nil
}
