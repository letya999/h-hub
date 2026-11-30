package svc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/mcpworker"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// toolSpec resolves the live inventory only for explicitly selected workers.
func toolSpec(s *Server, ctx context.Context, space, requested string) (specView, string, error) {
	spec, digest, err := s.spec(ctx, space)
	if err != nil {
		return spec, "", err
	}
	for _, name := range spec.Tools.Names() {
		var err error
		spec, err = connectorCatalogSpec(ctx, s, spec, space, name)
		if err != nil {
			return spec, "", err
		}
		spec, err = resolveToolsetSpec(ctx, s, toolsetResolve{spec: spec, digest: digest, space: space, requested: requested, name: name})
		if err != nil {
			return spec, "", err
		}
	}
	return spec, digest, nil
}

func connectorCatalogSpec(ctx context.Context, s *Server, spec specView, space, name string) (specView, error) {
	if name != "connectors" || spec.Tools.Executor(name) != "toolhub" {
		return spec, nil
	}
	ts, err := connectorToolset(ctx, s, space)
	if err != nil {
		return spec, err
	}
	return cloneCatalogWithConnectors(spec, ts), nil
}

type toolsetResolve struct {
	spec            specView
	digest, space   string
	requested, name string
}

func resolveToolsetSpec(ctx context.Context, s *Server, in toolsetResolve) (specView, error) {
	spec := in.spec
	name := in.name
	kind := spec.Tools.Executor(name)
	if kind != "mcp" && kind != "cli" {
		return spec, nil
	}
	recipe := s.deps.WorkerProfiles[name].OCI
	if recipe == nil || recipe.Executor != kind || registry[name].Name != "" {
		return spec, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if spec.catalog == nil {
		spec.catalog = maps.Clone(registry)
	}
	if in.requested != "" && name != in.requested {
		spec.catalog[name] = toolset{Name: name, Executor: kind}
		return spec, nil
	}
	req := sv1.ClaimWorkerReq{Owner: spec.owner, Space: in.space, Digest: in.digest, Profile: name, Key: rand.Text()}
	ts, err := resolveOCI(ctx, s, req, recipe, spec.Grants.Allow)
	if err != nil {
		return spec, err
	}
	spec.catalog[name] = ts
	return spec, nil
}

func resolveOCI(ctx context.Context, s *Server, req sv1.ClaimWorkerReq, recipe *wv1.OCI, grants []string) (toolset, error) {
	ts := toolset{Name: req.Profile, Executor: recipe.Executor}
	names := slices.Sorted(maps.Keys(recipe.Tools))
	names = slices.DeleteFunc(names, func(name string) bool {
		return !slices.Contains(grants, recipe.Tools[name])
	})
	if len(names) == 0 {
		return ts, nil
	}
	if recipe.Executor == "cli" {
		ts.Tools = []toolDef{{Name: names[0], Capability: recipe.Tools[names[0]], Description: names[0],
			Parameters: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)}}
		return ts, nil
	}
	var found mcpworker.Inventory
	err := useOCIWorker(ctx, s, req, func(w sv1.ClaimWorkerResp) error {
		var err error
		found, err = mcpworker.Probe(ctx, mcpworker.Worker{Slot: w.SocketSlot, Token: w.Token, Key: req.Key})
		if err != nil {
			return fmt.Errorf("probe selected OCI worker: %w", err)
		}
		return nil
	})
	if err != nil || found.Digest != recipe.Inventory {
		return ts, err
	}
	for _, name := range names {
		tool := found.Tools[name]
		if tool == nil {
			return ts, errors.New("approved MCP tool missing from inventory")
		}
		params, err := json.Marshal(tool.InputSchema)
		if err != nil {
			return ts, fmt.Errorf("encode projected MCP schema: %w", err)
		}
		ts.Tools = append(ts.Tools, toolDef{Name: name, Description: tool.Description, Parameters: params, Capability: recipe.Tools[name]})
	}
	return ts, nil
}

func useOCIWorker(ctx context.Context, s *Server, req sv1.ClaimWorkerReq, use func(sv1.ClaimWorkerResp) error) error {
	req, err := admitWorker(s, req, sv1.ClaimWorkerOp)
	if err != nil {
		return err
	}
	controller, err := s.spawnClient(ctx)
	if err != nil {
		return err
	}
	w, err := claimOCI(ctx, controller, req)
	if err != nil {
		return err
	}
	callErr := use(w)
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	action := sv1.RetireWorkerLease
	_, leaseErr := controller.WorkerLease(settle, sv1.WorkerLeaseReq{Owner: req.Owner, Space: req.Space,
		Worker: w.Worker, Generation: w.Generation, Lease: w.Lease, Action: action})
	return errors.Join(callErr, leaseErr)
}

// Reuse the lease key when a claim response is lost or a retiring generation still owns the slot.
func claimOCI(ctx context.Context, controller *sv1.Client, req sv1.ClaimWorkerReq) (sv1.ClaimWorkerResp, error) {
	ctx, cancel := context.WithTimeout(ctx, thv1.ProjectionTimeout)
	defer cancel()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		w, err := claimReadyWorker(ctx, controller, req)
		code := herrors.CodeOf(err)
		if err == nil || (code != herrors.CodeConflict && code != herrors.CodeCapacity && code != herrors.CodeUnavailable) {
			return w, err
		}
		select {
		case <-ctx.Done():
			return w, fmt.Errorf("await available OCI worker: %w", err)
		case <-tick.C:
		}
	}
}

func invokeOCI(s *Server, ctx context.Context, c toolCall) (json.RawMessage, error) {
	if c.key == "" || len(c.key) > 256 {
		return nil, herrors.New(herrors.CodeInvalid, "err.missing-input")
	}
	req := sv1.ClaimWorkerReq{Owner: c.claims.Owner, Space: c.claims.Space, Digest: c.specDigest, Profile: c.ts.Name,
		Key: fmt.Sprintf("oci-%x", sha256.Sum256([]byte(c.claims.Run+"\x00"+c.key)))}
	receipt := terminalCall{id: req.Key, digest: fmt.Sprintf("%x", sha256.Sum256(
		[]byte(c.ts.Name+"\x00"+c.name+"\x00"+c.specDigest+"\x00"+string(c.args))))}
	return useOCIOnce(ctx, s, req, receipt, func(w sv1.ClaimWorkerResp) (json.RawMessage, error) {
		return callOCI(ctx, c, w, req.Key, s.deps.WorkerProfiles[req.Profile].OCI)
	})
}

func useOCIOnce(ctx context.Context, s *Server, req sv1.ClaimWorkerReq, receipt terminalCall,
	call func(sv1.ClaimWorkerResp) (json.RawMessage, error)) (json.RawMessage, error) {
	if raw, found, err := terminalResult(s, ctx, receipt); found || err != nil {
		return raw, err
	}
	var raw json.RawMessage
	err := useOCIWorker(ctx, s, req, func(w sv1.ClaimWorkerResp) error {
		accepted, err := beginTerminal(s, ctx, receipt)
		if err != nil {
			return err
		}
		if !accepted {
			raw, err = terminalReplay(s, ctx, receipt)
			return err
		}
		raw, err = call(w)
		settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err != nil {
			return errors.Join(err, finishTerminal(s, settle, receipt, nil, terminalUncertain(err)))
		}
		return finishTerminal(s, settle, receipt, raw, nil)
	})
	return raw, err
}

func callOCI(ctx context.Context, c toolCall, w sv1.ClaimWorkerResp, key string, recipe *wv1.OCI) (json.RawMessage, error) {
	if c.ts.Executor == "cli" {
		return callCLI(ctx, w, key, c.args)
	}
	result, err := mcpworker.Call(ctx, mcpworker.Worker{Slot: w.SocketSlot, Token: w.Token, Key: key},
		recipe.Inventory, &mcp.CallToolParams{Name: c.name, Arguments: c.args})
	if err != nil {
		return nil, fmt.Errorf("invoke reviewed MCP worker: %w", err)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("encode MCP result: %w", err)
	}
	return raw, nil
}
