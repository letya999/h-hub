package svc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"sync"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const (
	maxWorkspaceBytes   = 64 << 10
	maxWorkspaceEntries = 256
	maxWorkspaceDepth   = 16
	maxWorkspacePath    = 1024
)

type workspaceStorage struct {
	dir   string
	write sync.Mutex
}

type workspaceRequest struct {
	Operation string
	fileArguments
}

type workspaceResult struct {
	Entries []string `json:"entries,omitempty"`
	Text    string   `json:"text,omitempty"`
	OK      bool     `json:"ok"`
}

type workspaceAction struct {
	write bool
	run   func(*os.Root, string, workspaceRequest) (workspaceResult, error)
}

var workspaceActions = map[string]workspaceAction{
	"list":   {run: listWorkspace},
	"read":   {run: readWorkspace},
	"search": {run: searchWorkspace},
	"write":  {write: true, run: replaceWorkspace},
	"edit":   {write: true, run: editWorkspace},
	"mkdir":  {write: true, run: mkdirWorkspace},
	"remove": {write: true, run: removeWorkspace},
}

func (w *workspaceStorage) runWorkspaceAction(space string, nodes []sv1.WorkspaceNode, req workspaceRequest) (workspaceResult, error) {
	var out workspaceResult
	action, ok := workspaceActions[req.Operation]
	if !ok {
		return out, fileRefusal("err.invalid-arg")
	}
	if req.Operation == "list" && req.Path == "." {
		for _, node := range nodes {
			out.Entries = append(out.Entries, strings.TrimPrefix(node.Path, "/")+"/")
		}
		out.OK = true
		return out, nil
	}
	node, rel, err := workspacePath(nodes, req.Path, action.write)
	if err != nil {
		return out, err
	}
	if sv1.WorkspaceContains(sv1.WorkspaceSkillRoot, node) {
		return out, fileRefusal("err.workspace-outside")
	}
	if action.write {
		w.write.Lock()
		defer w.write.Unlock()
	}
	root, err := w.openWorkspace(space)
	if err != nil {
		return out, err
	}
	defer root.Close() //nolint:errcheck // directory handle
	return applyWorkspaceAction(root, node, rel, action, req)
}

func applyWorkspaceAction(space *os.Root, node, rel string, action workspaceAction, req workspaceRequest) (workspaceResult, error) {
	var out workspaceResult
	root, err := openWorkspaceNode(space, strings.TrimPrefix(node, "/"))
	if err != nil {
		return out, err
	}
	defer root.Close() //nolint:errcheck // directory handle
	if err := refuseWorkspaceLinks(root, rel); err != nil {
		return out, err
	}
	out, err = action.run(root, rel, req)
	if err == nil {
		out.OK = true
	}
	return out, err
}

func (w *workspaceStorage) workspaceRoot() (*os.Root, error) {
	root, err := os.OpenRoot(w.dir)
	if err != nil {
		return nil, fmt.Errorf("open workspace storage: %w", err)
	}
	return root, nil
}

func (w *workspaceStorage) openWorkspace(space string) (*os.Root, error) {
	if !sv1.ValidWorkspaceSpace(space) {
		return nil, fileRefusal("err.workspace-path")
	}
	root, err := w.workspaceRoot()
	if err != nil {
		return nil, err
	}
	defer root.Close() //nolint:errcheck // directory handle
	return openWorkspaceNode(root, path.Join(sv1.WorkspaceSubtree, space))
}

func openWorkspaceNode(root *os.Root, node string) (*os.Root, error) {
	if err := refuseWorkspaceLinks(root, node); err != nil {
		return nil, err
	}
	child, err := root.OpenRoot(node)
	if err != nil {
		return nil, workspaceIO(err)
	}
	return child, nil
}

func workspacePath(nodes []sv1.WorkspaceNode, input string, write bool) (node, rel string, err error) {
	if err := checkWorkspacePath(input); err != nil {
		return "", "", err
	}
	addr := "/" + input
	if write && sv1.WorkspaceReadOnly(addr) {
		return "", "", fileRefusal("err.workspace-read-only")
	}
	i := slices.IndexFunc(nodes, func(node sv1.WorkspaceNode) bool { return sv1.WorkspaceContains(node.Path, addr) })
	if i < 0 {
		return "", "", fileRefusal("err.workspace-outside")
	}
	chosen := nodes[i]
	if write && (chosen.Mode != "rw" || chosen.Path == addr) {
		return "", "", fileRefusal("err.workspace-read-only")
	}
	if chosen.Path == addr {
		return chosen.Path, ".", nil
	}
	return chosen.Path, strings.TrimPrefix(addr, chosen.Path+"/"), nil
}

func checkWorkspacePath(input string) error {
	if strings.HasPrefix(input, "/") {
		return fileRefusal("err.workspace-absolute")
	}
	if input == "." || !fs.ValidPath(input) || strings.ContainsAny(input, "\\\x00:") {
		return fileRefusal("err.workspace-path")
	}
	if len(input) > maxWorkspacePath || strings.Count(input, "/") >= maxWorkspaceDepth {
		return fileRefusal("err.workspace-depth")
	}
	return nil
}

func refuseWorkspaceLinks(root *os.Root, name string) error {
	var prefix string
	for _, part := range strings.Split(name, "/") {
		prefix = path.Join(prefix, part)
		info, err := root.Lstat(prefix)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return workspaceIO(err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fileRefusal("err.workspace-symlink")
		}
	}
	return nil
}

func fileRefusal(key string) error {
	return herrors.New(herrors.CodeInvalid, key)
}
