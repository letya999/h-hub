package svc

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path"
	"strings"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/config"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

func mountWorkspace(s *Server, mux *http.ServeMux, verify httpapi.Verifier) {
	verify = workspaceVerifier(verify)
	mountWorkspaceSkills(s, mux, verify)
	for name, op := range thv1.WorkspaceOps(s.workspace.prepareWorkspace, s.workspace.purgeWorkspace) {
		mux.Handle("POST /v1/"+name, httpapi.HandleAuth(verify,
			func(w http.ResponseWriter, req *http.Request, _ httpapi.Principal) error {
				return s.opErr(w, req, name, op)
			}))
	}
}

func workspaceVerifier(verify httpapi.Verifier) httpapi.Verifier {
	return func(req *http.Request) (httpapi.Principal, error) {
		p, err := verify(req)
		if err != nil {
			return p, fmt.Errorf("workspace service identity: %w", err)
		}
		if p.Sub != "spawn-controller" {
			return p, herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		return p, nil
	}
}

func checkWorkspaceRequest(space, key string) error {
	if !sv1.ValidWorkspaceSpace(space) || !validWorkspaceKey(key) {
		return fileRefusal("err.invalid-arg")
	}
	return nil
}

func validWorkspaceKey(key string) bool { return key != "" && len(key) <= 256 }

func (w *workspaceStorage) prepareWorkspace(_ context.Context, req thv1.PrepareWorkspaceReq) (thv1.PrepareWorkspaceResp, error) {
	var out thv1.PrepareWorkspaceResp
	if err := checkWorkspaceRequest(req.Space, req.Key); err != nil {
		return out, err
	}
	if req.Owner == "" || req.Digest == "" {
		return out, fileRefusal("err.missing-input")
	}
	if err := sv1.ValidateWorkspaceNodes(req.Nodes); err != nil {
		return out, fmt.Errorf("workspace policy: %w", err)
	}
	w.write.Lock()
	defer w.write.Unlock()
	root, err := w.workspaceRoot()
	if err != nil {
		return out, err
	}
	defer root.Close() //nolint:errcheck // directory handle
	if req.RequireTransfer {
		if err := config.RequireWorkspaceTransfer(root); err != nil {
			return out, fmt.Errorf("workspace unavailable: %w", err)
		}
	}
	base := path.Join(sv1.WorkspaceSubtree, req.Space)
	if err := refuseWorkspaceLinks(root, base); err != nil {
		return out, err
	}
	if err := root.MkdirAll(base, 0o755); err != nil {
		return out, workspaceIO(err)
	}
	child, err := openWorkspaceNode(root, base)
	if err != nil {
		return out, err
	}
	defer child.Close() //nolint:errcheck // directory handle
	return prepareWorkspaceNodes(child, base, req.Nodes)
}

func prepareWorkspaceNodes(root *os.Root, base string, nodes []sv1.WorkspaceNode) (thv1.PrepareWorkspaceResp, error) {
	var out thv1.PrepareWorkspaceResp
	for _, node := range nodes {
		if sv1.WorkspaceContains(sv1.WorkspaceSkillRoot, node.Path) {
			continue
		}
		rel := strings.TrimPrefix(node.Path, "/")
		if err := refuseWorkspaceLinks(root, rel); err != nil {
			return out, err
		}
		if err := root.MkdirAll(rel, 0o755); err != nil {
			return out, workspaceIO(err)
		}
		if node.Mode == "rw" {
			if err := root.Chmod(rel, 0o777); err != nil {
				return out, workspaceIO(err)
			}
		}
		out.Mounts = append(out.Mounts, thv1.WorkspaceMount{
			Subpath: path.Join(base, rel), Path: node.Path, ReadOnly: node.Mode != "rw"})
	}
	return out, nil
}

func (w *workspaceStorage) purgeWorkspace(_ context.Context, req thv1.PurgeWorkspaceReq) error {
	if err := checkWorkspaceRequest(req.Space, req.Key); err != nil {
		return err
	}
	w.write.Lock()
	defer w.write.Unlock()
	root, err := w.workspaceRoot()
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // directory handle
	space := path.Join(sv1.WorkspaceSubtree, req.Space)
	if err := refuseWorkspaceLinks(root, space); err != nil {
		return err
	}
	if err := root.RemoveAll(space); err != nil {
		return workspaceIO(err)
	}
	return nil
}
