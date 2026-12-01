package svc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
)

type terminalCall struct {
	id, digest string
	req        wv1.ExecReq
}

func terminalArguments(c toolCall) (terminalCall, error) {
	var out terminalCall
	if c.key == "" || len(c.key) > 256 {
		return out, herrors.New(herrors.CodeInvalid, "err.missing-input")
	}
	req, err := wv1.Decode(bytes.NewReader(c.args))
	if err != nil {
		return out, fmt.Errorf("terminal arguments: %w", err)
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return out, fmt.Errorf("encode terminal arguments: %w", err)
	}
	if len(raw) > wv1.MaxBody {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return terminalCall{id: fmt.Sprintf("terminal-%x", sha256.Sum256([]byte(c.claims.Run+"\x00"+c.key))),
		digest: fmt.Sprintf("%x", sha256.Sum256(raw)), req: req}, nil
}

func invokeTerminal(s *Server, ctx context.Context, c toolCall) (json.RawMessage, error) {
	if c.name != "terminal_exec" {
		return invokeTerminalSessionOp(s, ctx, c)
	}
	return invokeTerminalExec(s, ctx, c)
}

func invokeTerminalExec(s *Server, ctx context.Context, c toolCall) (json.RawMessage, error) {
	call, err := terminalArguments(c)
	if err != nil {
		return nil, err
	}
	if result, found, err := terminalResult(s, ctx, call); found || err != nil {
		return result, err
	}
	if pending, err := terminalApproval(s, ctx, c, call); pending != nil || err != nil {
		return pending, err
	}
	if err := authorizeTerminalSkill(s, ctx, c, call); err != nil {
		return nil, err
	}
	controller, err := s.spawnClient(ctx)
	if err != nil {
		return nil, err
	}
	worker, err := claimTerminalWorker(s, ctx, controller, sv1.ClaimWorkerReq{
		Owner: c.claims.Owner, Space: c.claims.Space, Digest: c.specDigest, Profile: "terminal", Key: terminalWorkerLease(c, call), Skill: call.req.Skill,
	})
	if err != nil {
		return nil, err
	}
	lease := sv1.WorkerLeaseReq{Owner: c.claims.Owner, Space: c.claims.Space, Worker: worker.Worker,
		Generation: worker.Generation, Lease: worker.Lease}
	return dispatchTerminal(s, ctx, c, call, terminalWorker{controller: controller, lease: lease, worker: worker})
}

func dispatchTerminal(s *Server, ctx context.Context, c toolCall, call terminalCall, target terminalWorker) (json.RawMessage, error) {
	if err := recheckTerminalSkill(s, ctx, c, call, target); err != nil {
		return nil, err
	}
	if accepted, err := beginTerminal(s, ctx, call); err != nil || !accepted {
		if err != nil {
			return nil, err
		}
		return terminalReplay(s, ctx, call)
	}
	return runTerminal(s, ctx, c, call, target)
}

func terminalApproval(s *Server, ctx context.Context, c toolCall, call terminalCall) (json.RawMessage, error) {
	program, dir := "", ""
	if skill := call.req.Skill; skill != nil {
		program, dir = skill.Script, path.Join(skill.Name, skill.Revision)
	} else {
		program, dir = call.req.Command, path.Clean(call.req.Workdir)
		if len(call.req.Argv) > 0 {
			program = call.req.Argv[0]
		}
		if len(program) > 80 {
			program = program[:80]
		}
	}
	prompt := locale.T(locale.EN, "tool.terminal.approve", "program", program, "path", dir)
	pending, err := ownerreq.ApproveAction(s.oreq, ctx, c.claims, call.digest, prompt)
	if err != nil {
		return nil, fmt.Errorf("terminal approval: %w", err)
	}
	if pending.State == "pending" {
		return ownerRequestResult(pending)
	}
	return nil, nil
}

func terminalWorkerLease(c toolCall, call terminalCall) string {
	if call.req.Skill != nil {
		return call.id
	}
	return fmt.Sprintf("terminal-worker-%x", sha256.Sum256([]byte(c.claims.Owner+"\x00"+c.claims.Space+"\x00"+c.specDigest)))
}

func claimReadyWorker(ctx context.Context, controller *sv1.Client, req sv1.ClaimWorkerReq) (sv1.ClaimWorkerResp, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	wait := time.NewTicker(50 * time.Millisecond)
	defer wait.Stop()
	for {
		res, err := controller.ClaimWorker(ctx, req)
		if err != nil {
			return res, fmt.Errorf("claim worker: %w", err)
		}
		if res.Ready {
			if res.SocketSlot <= 0 || res.Token == "" {
				return res, herrors.New(herrors.CodeUnavailable, "err.unavailable")
			}
			return res, nil
		}
		select {
		case <-ctx.Done():
			return res, fmt.Errorf("await worker readiness: %w", ctx.Err())
		case <-wait.C:
		}
	}
}

func claimTerminalWorker(s *Server, ctx context.Context, controller *sv1.Client, req sv1.ClaimWorkerReq) (sv1.ClaimWorkerResp, error) {
	req, err := admitWorker(s, req, sv1.ClaimWorkerOp)
	if err != nil {
		return sv1.ClaimWorkerResp{}, err
	}
	return claimReadyWorker(ctx, controller, req)
}

type terminalWorker struct {
	controller *sv1.Client
	lease      sv1.WorkerLeaseReq
	worker     sv1.ClaimWorkerResp
}

func runTerminal(s *Server, ctx context.Context, c toolCall, call terminalCall, target terminalWorker) (json.RawMessage, error) {
	raw, runErr := callTerminal(ctx, call, target.worker)
	if runErr == nil {
		runErr = saveTerminalSession(s, ctx, c, target, raw)
	}
	action := sv1.ReleaseWorkerLease
	if sessionRunning(raw) {
		action = sv1.RenewWorkerLease
	}
	if call.req.Skill != nil {
		action = sv1.RetireWorkerLease
	}
	if herrors.CodeOf(runErr) == herrors.CodeUnavailable && runErr != nil {
		runErr = terminalUncertain(runErr)
		action = sv1.RetireWorkerLease
	}
	record, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	resultErr := finishTerminal(s, record, call, raw, runErr)
	target.lease.Action = action
	if _, err := target.controller.WorkerLease(record, target.lease); err != nil && s.l != nil {
		s.l.Error(record, "settle terminal worker lease", err)
	}
	if resultErr != nil {
		return nil, terminalUncertain(resultErr)
	}
	return raw, runErr
}

func callTerminal(ctx context.Context, call terminalCall, worker sv1.ClaimWorkerResp) (json.RawMessage, error) {
	peer := wv1.NewHTTPClient(wv1.SocketPath(worker.SocketSlot), worker.Token,
		time.Duration(call.req.TimeoutMS)*time.Millisecond+3*time.Second)
	var res wv1.ExecResp
	if err := peer.DoLimit(ctx, httpapi.Call{Method: http.MethodPost, Path: wv1.ExecPath,
		Req: call.req, Resp: &res, Key: call.id, Limit: 256 << 10}); err != nil {
		return nil, fmt.Errorf("execute terminal command: %w", err)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return nil, fmt.Errorf("encode terminal result: %w", err)
	}
	return raw, nil
}

func terminalUncertain(cause error) error {
	err := herrors.Wrap(herrors.CodeUncertain, "err.terminal-uncertain", cause)
	err.Retryable = false
	return err
}

func authorizeTerminalSkill(s *Server, ctx context.Context, c toolCall, call terminalCall) error {
	if call.req.Skill == nil {
		return nil
	}
	admitted, err := s.admit(ctx, c.claims.Run, c.claims.Digest, "skills", "skills_read")
	if err != nil {
		return err
	}
	if !admitted.allowed {
		return herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return authorizeRegistrySkillRun(s, ctx, terminalSkillScope(c), *call.req.Skill)
}

func recheckTerminalSkill(s *Server, ctx context.Context, c toolCall, call terminalCall, target terminalWorker) error {
	if call.req.Skill == nil {
		return nil
	}
	err := authorizeRegistrySkillRun(s, ctx, terminalSkillScope(c), *call.req.Skill)
	if err != nil {
		record, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		target.lease.Action = sv1.RetireWorkerLease
		if _, releaseErr := target.controller.WorkerLease(record, target.lease); releaseErr != nil {
			return errors.Join(err, fmt.Errorf("retire refused skill worker: %w", releaseErr))
		}
	}
	return err
}

func terminalSkillScope(c toolCall) thv1.SkillInventoryReq {
	return thv1.SkillInventoryReq{Owner: c.claims.Owner, Space: c.claims.Space, Digest: c.specDigest}
}

// sessionRunning reports whether an exec response left a live session
// whose worker lease must be renewed rather than released.
func sessionRunning(raw json.RawMessage) bool {
	var res wv1.ExecResp
	if err := json.Unmarshal(raw, &res); err != nil {
		return false
	}
	return res.Status == "running" && res.Session != ""
}

// invokeTerminalSessionOp drives write, read, close and session listing
// against the worker already approved through terminal_exec. These
// operations need no fresh owner approval: the interactive boundary was
// approved when the session was opened.
func invokeTerminalSessionOp(s *Server, ctx context.Context, c toolCall) (json.RawMessage, error) {
	target, err := prepareTerminalSessionOp(s, ctx, c)
	if err != nil {
		return nil, err
	}
	res, runErr := target.op.forward(ctx, target.peer())
	record, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := target.settle(record, res); err != nil && s.l != nil {
		s.l.Error(record, "settle terminal session lease", err)
	}
	if runErr != nil {
		return nil, runErr
	}
	if err := target.store(record, s, res); err != nil {
		return nil, terminalUncertain(err)
	}
	return res, nil
}

type terminalSessionTarget struct {
	op         terminalOp
	stored     terminalSessionRow
	controller *sv1.Client
	worker     sv1.ClaimWorkerResp
	owner      string
	space      string
}

func prepareTerminalSessionOp(s *Server, ctx context.Context, c toolCall) (terminalSessionTarget, error) {
	var target terminalSessionTarget
	op, err := terminalSessionOp(c)
	if err != nil {
		return target, err
	}
	target.op = op
	if !op.isList {
		stored, err := loadTerminalSession(s, ctx, c, op.session())
		if err != nil {
			return target, err
		}
		target.stored = stored
		target.op = op.withCursor(stored.cursor)
	}
	controller, err := s.spawnClient(ctx)
	if err != nil {
		return target, err
	}
	target.controller = controller
	worker, err := claimTerminalWorker(s, ctx, controller, sv1.ClaimWorkerReq{
		Owner: c.claims.Owner, Space: c.claims.Space, Digest: c.specDigest, Profile: "terminal", Key: terminalWorkerLease(c, terminalCall{}),
	})
	if err != nil {
		return target, err
	}
	if !op.isList && (worker.Worker != target.stored.worker || worker.Generation != target.stored.generation) {
		return target, herrors.New(herrors.CodeStale, "err.stale")
	}
	target.worker = worker
	target.owner = c.claims.Owner
	target.space = c.claims.Space
	return target, nil
}

func (target terminalSessionTarget) peer() *httpapi.Client {
	return wv1.NewHTTPClient(wv1.SocketPath(target.worker.SocketSlot), target.worker.Token, 70*time.Second)
}

func (target terminalSessionTarget) settle(ctx context.Context, res json.RawMessage) error {
	lease := sv1.WorkerLeaseReq{Owner: target.owner, Space: target.space, Worker: target.worker.Worker,
		Generation: target.worker.Generation, Lease: target.worker.Lease, Action: target.op.leaseAction(res)}
	_, err := target.controller.WorkerLease(ctx, lease)
	if err != nil {
		return fmt.Errorf("settle terminal session lease: %w", err)
	}
	return nil
}

func (target terminalSessionTarget) store(ctx context.Context, s *Server, res json.RawMessage) error {
	if target.op.isList {
		return nil
	}
	return updateTerminalSession(s, ctx, target.stored, res, target.op.path == wv1.ClosePath)
}

type terminalOp struct {
	key    string
	path   string
	req    any
	resp   any
	isList bool
}

func (op terminalOp) forward(ctx context.Context, peer *httpapi.Client) (json.RawMessage, error) {
	if err := peer.DoLimit(ctx, httpapi.Call{Method: http.MethodPost, Path: op.path,
		Req: op.req, Resp: op.resp, Key: op.key, Limit: 300 << 10}); err != nil {
		return nil, fmt.Errorf("terminal session operation: %w", err)
	}
	raw, err := json.Marshal(op.resp)
	if err != nil {
		return nil, fmt.Errorf("encode terminal session result: %w", err)
	}
	return raw, nil
}

func (op terminalOp) session() string {
	switch req := op.req.(type) {
	case wv1.WriteReq:
		return req.Session
	case wv1.ReadReq:
		return req.Session
	case wv1.CloseReq:
		return req.Session
	}
	return ""
}

func (op terminalOp) withCursor(cursor uint64) terminalOp {
	switch req := op.req.(type) {
	case wv1.WriteReq:
		if req.Since < cursor {
			req.Since = cursor
		}
		op.req = req
	case wv1.ReadReq:
		if !req.Spill && req.Since < cursor {
			req.Since = cursor
		}
		op.req = req
	}
	return op
}

// leaseAction renews while the session lives and releases it otherwise.
func (op terminalOp) leaseAction(raw json.RawMessage) string {
	if op.isList {
		return sv1.RenewWorkerLease
	}
	var res wv1.SessionResp
	if err := json.Unmarshal(raw, &res); err == nil && res.Status == "running" {
		return sv1.RenewWorkerLease
	}
	return sv1.ReleaseWorkerLease
}

func terminalSessionOp(c toolCall) (terminalOp, error) {
	key := fmt.Sprintf("terminal-%x", sha256.Sum256([]byte(c.claims.Run+"\x00"+c.key)))
	op := terminalOp{key: key}
	switch c.name {
	case "terminal_write":
		var req wv1.WriteReq
		if err := json.Unmarshal(c.args, &req); err != nil {
			return op, fmt.Errorf("terminal write arguments: %w", err)
		}
		op.path, op.req, op.resp = wv1.WritePath, req, &wv1.SessionResp{}
	case "terminal_read":
		var req wv1.ReadReq
		if err := json.Unmarshal(c.args, &req); err != nil {
			return op, fmt.Errorf("terminal read arguments: %w", err)
		}
		op.path, op.req, op.resp = wv1.ReadPath, req, &wv1.SessionResp{}
	case "terminal_close":
		var req wv1.CloseReq
		if err := json.Unmarshal(c.args, &req); err != nil {
			return op, fmt.Errorf("terminal close arguments: %w", err)
		}
		op.path, op.req, op.resp = wv1.ClosePath, req, &wv1.SessionResp{}
	case "terminal_sessions":
		op.path, op.req, op.resp, op.isList = wv1.ListPath, struct{}{}, &wv1.ListResp{}, true
	default:
		return op, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return op, nil
}
