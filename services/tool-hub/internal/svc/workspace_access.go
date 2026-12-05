package svc

import (
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
	"sync"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/workspacefs"
)

type workspaceStorage struct {
	dir   string
	write sync.Mutex
}

type workspaceRequest struct {
	Operation string
	fileArguments
}

func (w *workspaceStorage) runWorkspaceAction(space string, nodes []sv1.WorkspaceNode, req workspaceRequest) (workspacefs.Result, error) {
	var out workspacefs.Result
	action, ok := workspacefs.Lookup(req.Operation)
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
	node, rel, err := workspacePath(nodes, req.Path, action.Write)
	if err != nil {
		return out, err
	}
	if sv1.WorkspaceContains(sv1.WorkspaceSkillRoot, node) {
		return out, fileRefusal("err.workspace-outside")
	}
	if action.Write {
		w.write.Lock()
		defer w.write.Unlock()
	}
	root, err := w.openWorkspace(space)
	if err != nil {
		return out, err
	}
	defer root.Close()                                      //nolint:errcheck // directory handle
	return action.Apply(root, node, rel, req.fileArguments) //nolint:wrapcheck // the tool handler adds the operation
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
	defer root.Close()                                                        //nolint:errcheck // directory handle
	return workspacefs.OpenNode(root, path.Join(sv1.WorkspaceSubtree, space)) //nolint:wrapcheck // preserve rooted workspace refusal
}

func workspacePath(nodes []sv1.WorkspaceNode, input string, write bool) (node, rel string, err error) {
	if err := workspacefs.CheckPath(input); err != nil {
		return "", "", fmt.Errorf("check workspace path: %w", err)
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

func fileRefusal(key string) error {
	return herrors.New(herrors.CodeInvalid, key)
}
