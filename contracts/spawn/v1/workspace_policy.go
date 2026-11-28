package v1

import (
	"io/fs"
	"slices"
	"strings"

	herrors "github.com/letya999/h-hub/shared/errors"
)

const (
	WorkspaceSubtree   = "workspaces"
	WorkspaceSkillRoot = "/skills"
)

// WorkspaceLayout is the ordered node list in the effective passport.
type WorkspaceLayout struct {
	Nodes []WorkspaceNode `json:"nodes"`
}

// WorkspacePolicy is the mount policy subset of the workspace passport.
type WorkspacePolicy struct {
	Layout   WorkspaceLayout `json:"layout"`
	Writable []string        `json:"writable,omitempty"`
}

var reservedWorkspaceRoots = []string{"/config", "/inbox", "/vault", WorkspaceSkillRoot}

// Validate checks that writable policy references writable layout nodes.
func (w WorkspacePolicy) Validate() error {
	if err := ValidateWorkspaceNodes(w.Layout.Nodes); err != nil {
		return err
	}
	for _, writable := range w.Writable {
		if !slices.ContainsFunc(w.Layout.Nodes, func(node WorkspaceNode) bool {
			return node.Path == writable && node.Mode == "rw"
		}) {
			return invalidWorkspaceNode(writable)
		}
	}
	return nil
}

// WorkspaceContains matches a node and its descendants at path boundaries.
func WorkspaceContains(root, file string) bool {
	return file == root || strings.HasPrefix(file, root+"/")
}

// WorkspaceReadOnly reports reserved workspace nodes.
func WorkspaceReadOnly(file string) bool {
	return slices.ContainsFunc(reservedWorkspaceRoots, func(root string) bool {
		return WorkspaceContains(root, file)
	})
}

// ValidWorkspaceSpace limits a space identifier to one safe path component.
func ValidWorkspaceSpace(space string) bool {
	return space != "." && fs.ValidPath(space) && !strings.ContainsAny(space, "/\\\x00:")
}

// ValidateWorkspaceNodes rejects unsafe, overlapping or reserved writable mounts.
func ValidateWorkspaceNodes(nodes []WorkspaceNode) error {
	for i, node := range nodes {
		if !validWorkspaceNode(node) || slices.ContainsFunc(nodes[:i], func(other WorkspaceNode) bool {
			return WorkspaceContains(other.Path, node.Path) || WorkspaceContains(node.Path, other.Path)
		}) {
			return invalidWorkspaceNode(node.Path)
		}
	}
	return nil
}

func invalidWorkspaceNode(node string) error {
	return herrors.New(herrors.CodeInvalid, "err.workspace-layout").With("path", node) //nolint:wrapcheck // shared error form
}

func validWorkspaceNode(node WorkspaceNode) bool {
	rel, absolute := strings.CutPrefix(node.Path, "/")
	if !absolute || rel == "." || !fs.ValidPath(rel) || strings.ContainsAny(rel, "\\\x00:") {
		return false
	}
	switch node.Mode {
	case "", "ro":
		return true
	case "rw":
		return !WorkspaceReadOnly(node.Path)
	}
	return false
}

// EffectiveWorkspaceNodes resolves the writable allowlist for runtime mounts and file calls.
func EffectiveWorkspaceNodes(layout []WorkspaceNode, writable []string) []WorkspaceNode {
	nodes := slices.Clone(layout)
	for i, node := range nodes {
		if node.Mode != "rw" || !slices.Contains(writable, node.Path) || WorkspaceReadOnly(node.Path) {
			nodes[i].Mode = "ro"
		}
	}
	slices.SortFunc(nodes, func(a, b WorkspaceNode) int { return strings.Compare(a.Path, b.Path) })
	return nodes
}
