package svc

import (
	"context"
	"fmt"
	"os"
	"path"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

func openRegistryProjection(s *Server, space string) (*os.Root, error) {
	if !sv1.ValidWorkspaceSpace(space) {
		return nil, fileRefusal("err.workspace-path")
	}
	root, err := skillProjectionRoot(s)
	if err != nil {
		return nil, err
	}
	defer root.Close() //nolint:errcheck // directory handle
	return makeWorkspaceSpace(root, path.Join(sv1.WorkspaceSubtree, space))
}

func skillProjectionRoot(s *Server) (*os.Root, error) {
	root, err := os.OpenRoot(s.deps.SkillProjectionsDir)
	if err != nil {
		return nil, fmt.Errorf("open skill projections: %w", err)
	}
	return root, nil
}

func prepareSkillMounts(s *Server, ctx context.Context, space string, nodes []sv1.WorkspaceNode) (thv1.PrepareWorkspaceResp, error) {
	var out thv1.PrepareWorkspaceResp
	if err := ensureRegistrySpace(s, ctx, space); err != nil {
		return out, err
	}
	skillWrites.Lock()
	defer skillWrites.Unlock()
	root, err := openRegistryProjection(s, space)
	if err != nil {
		return out, err
	}
	defer root.Close() //nolint:errcheck // directory handle
	return prepareWorkspaceNodes(root, path.Join(sv1.WorkspaceSubtree, space), nodes)
}

func removeRegistryProjection(s *Server, ctx context.Context, rel string) error {
	skillWrites.Lock()
	defer skillWrites.Unlock()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("remove skill projection: %w", err)
	}
	root, err := skillProjectionRoot(s)
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // directory handle
	return removeWorkspaceTree(root, rel)
}
