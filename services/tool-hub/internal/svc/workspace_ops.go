package svc

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path"
	"strings"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/config"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/workspacefs"
)

func mountWorkspace(s *Server, mux *http.ServeMux, verify httpapi.Verifier) {
	verify = workspaceVerifier(verify)
	ops := thv1.WorkspaceOps(
		func(ctx context.Context, req thv1.PrepareWorkspaceReq) (thv1.PrepareWorkspaceResp, error) {
			return prepareWorkspace(s, ctx, req)
		},
		func(ctx context.Context, req thv1.PurgeWorkspaceReq) error {
			return purgeWorkspace(s, ctx, req)
		},
	)
	maps.Copy(ops, thv1.SkillWorkerOps(
		func(ctx context.Context, req thv1.PrepareSkillWorkerReq) (thv1.PrepareSkillWorkerResp, error) {
			return prepareSkillWorker(s, ctx, req)
		},
	))
	for name, op := range ops {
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

func prepareWorkspace(s *Server, ctx context.Context, req thv1.PrepareWorkspaceReq) (thv1.PrepareWorkspaceResp, error) {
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
	nodes, skills, err := workspaceMountNodes(req.Nodes)
	if err != nil {
		return out, err
	}
	out, err = s.workspace.prepareWorkspaceFiles(req, nodes)
	if err != nil || len(skills) == 0 {
		return out, err
	}
	projected, err := prepareSkillMounts(s, ctx, req.Space, skills)
	if err != nil {
		return thv1.PrepareWorkspaceResp{}, err
	}
	return mergeWorkspaceMounts(req.Nodes, out.Mounts, projected.Mounts), nil
}

func workspaceMountNodes(nodes []sv1.WorkspaceNode) (files, skills []sv1.WorkspaceNode, err error) {
	for _, node := range nodes {
		if !skillWorkspaceMount(node.Path) {
			files = append(files, node)
			continue
		}
		if !thv1.ValidSkillPath(strings.TrimPrefix(node.Path, "/")) {
			return nil, nil, fileRefusal("err.workspace-path")
		}
		skills = append(skills, node)
	}
	return files, skills, nil
}

func skillWorkspaceMount(path string) bool {
	return sv1.WorkspaceContains(sv1.WorkspaceSkillRoot, path)
}

func mergeWorkspaceMounts(nodes []sv1.WorkspaceNode, files, skills []thv1.WorkspaceMount) thv1.PrepareWorkspaceResp {
	out := thv1.PrepareWorkspaceResp{Mounts: make([]thv1.WorkspaceMount, 0, len(nodes))}
	for _, node := range nodes {
		if skillWorkspaceMount(node.Path) {
			out.Mounts, skills = append(out.Mounts, skills[0]), skills[1:]
		} else {
			out.Mounts, files = append(out.Mounts, files[0]), files[1:]
		}
	}
	return out
}

func (w *workspaceStorage) prepareWorkspaceFiles(req thv1.PrepareWorkspaceReq, nodes []sv1.WorkspaceNode) (thv1.PrepareWorkspaceResp, error) {
	var out thv1.PrepareWorkspaceResp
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
	child, err := makeWorkspaceSpace(root, base)
	if err != nil {
		return out, err
	}
	defer child.Close() //nolint:errcheck // directory handle
	return prepareWorkspaceNodes(child, base, nodes)
}

func makeWorkspaceSpace(root *os.Root, base string) (*os.Root, error) {
	if err := workspacefs.RefuseLinks(root, base); err != nil {
		return nil, fmt.Errorf("check workspace directory: %w", err)
	}
	if err := root.MkdirAll(base, 0o755); err != nil {
		return nil, fmt.Errorf("create workspace directory: %w", workspacefs.IOError(err))
	}
	return workspacefs.OpenNode(root, base) //nolint:wrapcheck // preserve the rooted path refusal
}

func prepareWorkspaceNodes(root *os.Root, base string, nodes []sv1.WorkspaceNode) (thv1.PrepareWorkspaceResp, error) {
	var out thv1.PrepareWorkspaceResp
	for _, node := range nodes {
		rel := strings.TrimPrefix(node.Path, "/")
		if err := workspacefs.RefuseLinks(root, rel); err != nil {
			return out, fmt.Errorf("check workspace mount: %w", err)
		}
		if err := root.MkdirAll(rel, 0o755); err != nil {
			return out, fmt.Errorf("create workspace mount: %w", workspacefs.IOError(err))
		}
		if node.Mode == "rw" {
			if err := root.Chmod(rel, 0o777); err != nil {
				return out, fmt.Errorf("set workspace mount permissions: %w", workspacefs.IOError(err))
			}
		}
		out.Mounts = append(out.Mounts, thv1.WorkspaceMount{
			Subpath: path.Join(base, rel), Path: node.Path, ReadOnly: node.Mode != "rw"})
	}
	return out, nil
}

func purgeWorkspace(s *Server, ctx context.Context, req thv1.PurgeWorkspaceReq) error {
	if err := checkWorkspaceRequest(req.Space, req.Key); err != nil {
		return err
	}
	space := path.Join(sv1.WorkspaceSubtree, req.Space)
	if err := s.workspace.purgeWorkspaceFiles(space); err != nil {
		return err
	}
	if err := withSkillSourceTx(s, ctx, func(tx *sql.Tx) error {
		return purgeRegistrySpace(ctx, tx, req.Space)
	}); err != nil {
		return err
	}
	return removeRegistryProjection(s, ctx, space)
}

func (w *workspaceStorage) purgeWorkspaceFiles(space string) error {
	w.write.Lock()
	defer w.write.Unlock()
	root, err := w.workspaceRoot()
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // directory handle
	return removeWorkspaceTree(root, space)
}

func removeWorkspaceTree(root *os.Root, space string) error {
	if err := workspacefs.RefuseLinks(root, space); err != nil {
		return fmt.Errorf("check workspace before removal: %w", err)
	}
	if err := root.RemoveAll(space); err != nil {
		return fmt.Errorf("remove workspace: %w", workspacefs.IOError(err))
	}
	return nil
}
