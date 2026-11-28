package svc

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/spawn-controller/internal/backend"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const workspaceStorage = sv1.WorkspaceSubtree

func (w WorkspacePassport) validateLayout() error {
	return (sv1.WorkspacePolicy{Layout: w.Layout, Writable: w.Writable}).Validate() //nolint:wrapcheck // contract error
}

func invalidWorkspaceNode(node string) error {
	return herrors.New(herrors.CodeInvalid, "err.workspace-layout").With("path", node) //nolint:wrapcheck // shared error form
}

// mountNodes resolves modes once for the container, explain and files.
func (w WorkspacePassport) mountNodes() []sv1.WorkspaceNode {
	return sv1.EffectiveWorkspaceNodes(w.Layout.Nodes, w.Writable)
}

func prepareWorkspaceMounts(s *Server, ctx context.Context, sp spaceRow, p Passports) ([]backend.WorkspaceMount, error) {
	client, err := workspaceClient(s, ctx)
	if err != nil {
		return nil, err
	}
	nodes := p.Workspace.mountNodes()
	plan, err := client.PrepareWorkspace(ctx, thv1.PrepareWorkspaceReq{
		Owner: sp.owner, Space: sp.id, Digest: sp.digest, Key: sp.id + "/" + sp.digest,
		Nodes: nodes, RequireTransfer: s.deps.Storage.RequireTransfer,
	})
	if err != nil {
		return nil, fmt.Errorf("prepare workspace: %w", err)
	}
	files := slices.DeleteFunc(slices.Clone(nodes), isSkillMount)
	mounts, err := acceptWorkspaceMounts(sp.id, files, plan.Mounts)
	if err != nil {
		return nil, err
	}
	return appendSkillMounts(s, sp.id, nodes, mounts)
}

func isSkillMount(node sv1.WorkspaceNode) bool {
	return sv1.WorkspaceContains(sv1.WorkspaceSkillRoot, node.Path)
}

func acceptWorkspaceMounts(space string, nodes []sv1.WorkspaceNode, plan []thv1.WorkspaceMount) ([]backend.WorkspaceMount, error) {
	if len(nodes) != len(plan) {
		return nil, fmt.Errorf("workspace mount plan does not match the passport")
	}
	mounts := make([]backend.WorkspaceMount, 0, len(nodes))
	for i, node := range nodes {
		subpath := path.Join(workspaceStorage, space, strings.TrimPrefix(node.Path, "/"))
		m := plan[i]
		if m.Subpath != subpath || m.Path != node.Path || m.ReadOnly != (node.Mode != "rw") {
			return nil, fmt.Errorf("workspace mount plan does not match %s", node.Path)
		}
		mounts = append(mounts, backend.WorkspaceMount{Subpath: m.Subpath, Path: m.Path, ReadOnly: m.ReadOnly})
	}
	return mounts, nil
}

func appendSkillMounts(s *Server, space string, nodes []sv1.WorkspaceNode, mounts []backend.WorkspaceMount) ([]backend.WorkspaceMount, error) {
	selected := slices.DeleteFunc(slices.Clone(nodes), func(node sv1.WorkspaceNode) bool { return !isSkillMount(node) })
	if len(selected) == 0 {
		return mounts, nil
	}
	skills, err := prepareWorkspace(s.deps.Storage.Projections.Path, space, WorkspacePassport{Layout: WorkspaceLayout{Nodes: selected}})
	if err != nil {
		return nil, err
	}
	for i := range skills {
		skills[i].Volume = s.deps.Storage.Projections.Volume
	}
	return append(mounts, skills...), nil
}

func workspaceClient(s *Server, ctx context.Context) (*thv1.Client, error) {
	client, err := restartPeer(s, ctx, "tool-hub", s.deps.ToolURL)
	if err != nil {
		return nil, err
	}
	return &thv1.Client{T: thv1.HTTP{C: client}}, nil
}

func (w WorkspacePassport) tree() []sv1.WorkspaceBranch {
	var branches []sv1.WorkspaceBranch
	for _, node := range w.mountNodes() {
		branches = addWorkspaceNode(branches, node, "")
	}
	return branches
}

func addWorkspaceNode(branches []sv1.WorkspaceBranch, node sv1.WorkspaceNode, prefix string) []sv1.WorkspaceBranch {
	next, _, _ := strings.Cut(strings.TrimPrefix(node.Path, prefix+"/"), "/")
	current := prefix + "/" + next
	index := slices.IndexFunc(branches, func(branch sv1.WorkspaceBranch) bool { return branch.Path == current })
	if index < 0 {
		branches = append(branches, sv1.WorkspaceBranch{WorkspaceNode: sv1.WorkspaceNode{Path: current}})
		index = len(branches) - 1
	}
	if current == node.Path {
		branches[index].WorkspaceNode = node
	} else {
		branches[index].Children = addWorkspaceNode(branches[index].Children, node, current)
	}
	return branches
}

func prepareWorkspace(dir, space string, w WorkspacePassport) ([]backend.WorkspaceMount, error) {
	if err := w.validateLayout(); err != nil {
		return nil, err
	}
	if !fs.ValidPath(space) || space == "." || strings.ContainsAny(space, "/\\") {
		return nil, invalidWorkspaceNode(space)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("workspace root: %w", err)
	}
	defer root.Close() //nolint:errcheck // directory handle
	base := path.Join(workspaceStorage, space)
	if err := refuseLinks(root, base); err != nil {
		return nil, err
	}
	if err := root.MkdirAll(base, 0o755); err != nil {
		return nil, fmt.Errorf("workspace space directory: %w", err)
	}
	spaceRoot, err := root.OpenRoot(base)
	if err != nil {
		return nil, fmt.Errorf("open space workspace: %w", err)
	}
	defer spaceRoot.Close() //nolint:errcheck // directory handle
	return prepareWorkspaceNodes(spaceRoot, base, w)
}

func prepareWorkspaceNodes(root *os.Root, base string, w WorkspacePassport) ([]backend.WorkspaceMount, error) {
	var mounts []backend.WorkspaceMount
	for _, node := range w.mountNodes() {
		rel := strings.TrimPrefix(node.Path, "/")
		if err := refuseLinks(root, rel); err != nil {
			return nil, err
		}
		if err := root.MkdirAll(rel, 0o755); err != nil {
			return nil, fmt.Errorf("workspace mount %s: %w", node.Path, err)
		}
		if node.Mode == "rw" {
			if err := root.Chmod(rel, 0o777); err != nil {
				return nil, fmt.Errorf("workspace write mode %s: %w", node.Path, err)
			}
		}
		mounts = append(mounts, backend.WorkspaceMount{Subpath: path.Join(base, rel), Path: node.Path, ReadOnly: node.Mode != "rw"})
	}
	return mounts, nil
}
