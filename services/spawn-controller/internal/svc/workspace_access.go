package svc

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

func workspaceScope(s *Server, ctx context.Context, req sv1.SkillInventoryReq) (string, WorkspacePassport, error) {
	var out WorkspacePassport
	principal := httpapi.PrincipalFrom(ctx)
	if principal == nil || principal.Purpose != "service" || principal.Sub != "tool-hub" {
		return "", out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if req.Owner == "" || req.Space == "" || req.Digest == "" {
		return "", out, herrors.New(herrors.CodeInvalid, "err.missing-input")
	}
	space, err := getSpace(ctx, s.db, req.Owner, req.Space)
	if err != nil {
		return "", out, err
	}
	if staleDigest(req.Digest, space.digest) {
		return "", out, herrors.ErrStale
	}
	p, err := specPassports(space)
	if err != nil {
		return "", out, err
	}
	return filepath.Join(s.deps.Storage.Projections.Path, workspaceStorage, space.id), p.Workspace, nil
}

func openWorkspaceNode(dir, node string) (*os.Root, error) {
	workspace, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open workspace: %w", err)
	}
	defer workspace.Close() //nolint:errcheck // directory handle
	if err := refuseLinks(workspace, node); err != nil {
		return nil, err
	}
	root, err := workspace.OpenRoot(node)
	if err != nil {
		return nil, workspaceIO(err)
	}
	return root, nil
}

func refuseLinks(root *os.Root, name string) error {
	var prefix string
	for _, part := range strings.Split(name, "/") {
		prefix = filepath.Join(prefix, part)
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
