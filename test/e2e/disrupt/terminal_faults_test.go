//go:build hhube2e

package disrupt

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestTerminalWorkerFaults(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "sys.kill-uncertain")
	killed := startFaultTerminal(t, "killed")
	if err := killed.docker.Kill(t.Context(), killed.container); err != nil {
		t.Fatal(err)
	}
	assertTerminalUncertain(t, <-killed.done)
	assertTerminalUncertain(t, killed.replay(t))
	testkit.Deny(t, "sys.kill-uncertain", killed.dispatches(t) == 1)
	killed.waitForRetirement(t)

	restarted := startFaultTerminal(t, "restarted")
	if err := restarted.docker.Restart(t.Context(), StackContainer("tool-hub")); err != nil {
		t.Fatal(err)
	}
	if err := <-restarted.done; err == nil {
		t.Fatal("in-flight terminal response survived restart")
	}
	health := httpapi.NewClientTimeout(ToolURL, "", time.Second)
	testkit.Poll(t, 12*time.Second, 100*time.Millisecond, func() bool {
		return health.Do(t.Context(), http.MethodGet, "/healthz", nil, nil) == nil
	})
	assertTerminalUncertain(t, restarted.replay(t))
	restarted.assertLive(t)
}

type terminalFault struct {
	scope      OwnerSpace
	req        thv1.InvokeReq
	client     *thv1.Client
	docker     *testkit.Docker
	worker     string
	container  string
	generation string
	lease      string
	done       chan error
}

func startFaultTerminal(t *testing.T, mark string) *terminalFault {
	t.Helper()
	owner := "terminal_" + mark + Nonce
	scope := OwnerSpace{Owner: owner, Space: EnsureSpace(t, owner, "terminal")}
	digest := activateFaultTerminal(t, scope)
	run := Idem("terminal-run", mark)
	token := MintRunToken(t, scope, Idem("terminal-job", mark), run, digest)
	f := &terminalFault{scope: scope, docker: testkit.NewDocker(t), done: make(chan error, 1),
		client: &thv1.Client{T: thv1.HTTP{C: httpapi.NewClientTimeout(ToolURL, token, 40*time.Second)}},
		req: thv1.InvokeReq{Run: run, Digest: digest, Toolset: "terminal", Tool: "terminal_exec", Key: Idem(mark),
			Arguments: json.RawMessage(`{"argv":["python3","-c","from pathlib import Path; import time; Path('started').write_text('running'); time.sleep(25)"],"workdir":"files","timeout_ms":30000}`)}}
	go func() { f.done <- f.replay(t) }()
	f.waitUntilRunning(t)
	return f
}

func activateFaultTerminal(t *testing.T, scope OwnerSpace) string {
	t.Helper()
	c := SpawnClient(t, scope)
	layers := []sv1.SubmitLayersReq{
		{Space: scope.Space, Role: "platform", Docs: json.RawMessage(`{"tools":{"core":["terminal"]}}`)},
		{Space: scope.Space, Role: "user", Docs: json.RawMessage(`{"grants":{"allow":["tools.use","terminal.exec"]},"config":{"approvals":{"mode":"auto"}}}`)},
	}
	var digest string
	for _, layer := range layers {
		if _, err := c.SubmitLayers(t.Context(), layer); err != nil {
			t.Fatal(err)
		}
		p, err := c.Preview(t.Context(), sv1.PreviewReq{Space: scope.Space})
		if err != nil {
			t.Fatal(err)
		}
		res, err := c.Activate(t.Context(), sv1.ActivateReq{Space: scope.Space, Base: p.Base, Candidate: p.Candidate})
		if err != nil {
			t.Fatal(err)
		}
		digest = res.Digest
	}
	return digest
}

func (f *terminalFault) replay(t *testing.T) error {
	t.Helper()
	_, err := f.client.Invoke(t.Context(), f.req)
	return err
}

func (f *terminalFault) waitUntilRunning(t *testing.T) {
	t.Helper()
	db := AdminDB(t, "spawn_controller")
	testkit.Poll(t, 12*time.Second, 100*time.Millisecond, func() bool {
		ctx := t.Context()
		err := db.QueryRowContext(ctx, `SELECT id, runtime, lease FROM intents WHERE kind='worker' AND space=$1`,
			f.scope.Space).Scan(&f.worker, &f.generation, &f.lease)
		if err != nil {
			return false
		}
		list, err := f.docker.List(ctx, "hhub.generation="+f.generation)
		if err != nil || len(list) != 1 {
			return false
		}
		f.container = list[0].ID
		raw, err := ExecDocker(f.container, "cat", "/workspace/files/started")
		return err == nil && string(raw) == "running"
	})
}

func (f *terminalFault) waitForRetirement(t *testing.T) {
	t.Helper()
	db := AdminDB(t, "spawn_controller")
	testkit.Poll(t, 10*time.Second, 100*time.Millisecond, func() bool {
		var state, reason string
		err := db.QueryRowContext(t.Context(), `SELECT m.state, i.stop_reason FROM intents i JOIN fsm.machines m
			ON m.kind=i.kind AND m.id=i.id WHERE i.id=$1 AND i.runtime=$2`, f.worker, f.generation).Scan(&state, &reason)
		return err == nil && state == "absent" && reason == "terminal-outcome-uncertain"
	})
}

func (f *terminalFault) assertLive(t *testing.T) {
	t.Helper()
	inspect, err := f.docker.ContainerInspect(t.Context(), f.container)
	if err != nil || !inspect.State.Running || inspect.Config.Labels["hhub.generation"] != f.generation {
		t.Fatalf("tool-hub restart lost the worker: running=%t, err=%v", inspect.State.Running, err)
	}
	if got := f.dispatches(t); got != 1 {
		t.Fatalf("restart issued %d command attempts", got)
	}
	state, err := WorkerControlClient(t).ClaimWorker(t.Context(), SignWorkerClaim(t, sv1.ClaimWorkerReq{
		Owner: f.scope.Owner, Space: f.scope.Space, Profile: "terminal",
		Digest: f.req.Digest, Key: f.lease,
	}))
	if err != nil || !state.Ready || state.Generation != f.generation || state.Worker != f.worker {
		t.Fatalf("restart lost the active lease: ready=%t generation=%q err=%v", state.Ready, state.Generation, err)
	}
}

func terminalMachineID(req thv1.InvokeReq) string {
	return fmt.Sprintf("terminal-%x", sha256.Sum256([]byte(req.Run+"\x00"+req.Key)))
}

func (f *terminalFault) dispatches(t *testing.T) int {
	t.Helper()
	var n int
	if err := AdminDB(t, "tool_hub").QueryRowContext(t.Context(),
		"SELECT count(*) FROM fsm.outbox WHERE kind='terminal-call' AND machine_id=$1 AND topic='execute-terminal-once'",
		terminalMachineID(f.req)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func assertTerminalUncertain(t *testing.T, err error) {
	t.Helper()
	var outcome *herrors.Error
	if !errors.As(err, &outcome) || outcome.Code != herrors.CodeUncertain || outcome.Retryable {
		t.Fatalf("command should have an uncertain outcome without retry: %v", err)
	}
}

func TestTerminalSessionRecovery(t *testing.T) {
	testkit.Req(t, "adr.terminal-hardening.session-durable", "adr.terminal-execution.bounded-continuation")
	owner := "sessowner" + Nonce
	scope := OwnerSpace{Owner: owner, Space: EnsureSpace(t, owner, "terminal-sessions")}
	digest := activateFaultTerminal(t, scope)
	invoke := func(tool, key, args string) (thv1.InvokeResp, error) {
		run := Idem("terminal-session-run", tool, key)
		token := MintRunToken(t, scope, Idem("terminal-session-job", tool, key), run, digest)
		client := &thv1.Client{T: thv1.HTTP{C: httpapi.NewClientTimeout(ToolURL, token, 40*time.Second)}}
		return client.Invoke(t.Context(), thv1.InvokeReq{Run: run, Digest: digest, Toolset: "terminal",
			Tool: tool, Key: key, Arguments: json.RawMessage(args)})
	}
	started, err := invoke("terminal_exec", Idem("sess-start"), `{"argv":["python3","-u","-c","import time; time.sleep(1); print('first',flush=True); time.sleep(4); print('second',flush=True)"],"workdir":"files","timeout_ms":10000,"yield_ms":1}`)
	if err != nil {
		t.Fatal(err)
	}
	var execOut wv1.ExecResp
	if err := json.Unmarshal(started.Result, &execOut); err != nil || execOut.Session == "" {
		t.Fatalf("session start %+v %v", execOut, err)
	}
	session := execOut.Session
	var first wv1.SessionResp
	testkit.Poll(t, 5*time.Second, 150*time.Millisecond, func() bool {
		res, err := invoke("terminal_read", Idem("sess-first", strconv.FormatUint(first.Cursor, 10)), `{"session":"`+session+`"}`)
		if err == nil {
			_ = json.Unmarshal(res.Result, &first)
		}
		return err == nil && strings.Contains(first.Output, "first")
	})
	if err := testkit.NewDocker(t).Restart(t.Context(), StackContainer("tool-hub")); err != nil {
		t.Fatal(err)
	}
	var continuation wv1.SessionResp
	testkit.Poll(t, 12*time.Second, 250*time.Millisecond, func() bool {
		res, err := invoke("terminal_read", Idem("sess-next", strconv.FormatUint(continuation.Cursor, 10)), `{"session":"`+session+`"}`)
		if err == nil {
			_ = json.Unmarshal(res.Result, &continuation)
		}
		return err == nil && strings.Contains(continuation.Output, "second")
	})
	if strings.Contains(continuation.Output, "first") {
		t.Fatalf("restart replayed consumed bytes: %q", continuation.Output)
	}
	assertSessionClose(t, scope, session, invoke)
	assertSpillContinuation(t, invoke)
}

func assertSessionClose(t *testing.T, scope OwnerSpace, session string,
	invoke func(string, string, string) (thv1.InvokeResp, error)) {
	t.Helper()
	assertSessionRefusals(t, scope, session, invoke)
	closeArgs := `{"session":"` + session + `"}`
	closed, err := invoke("terminal_close", Idem("sess-close"), closeArgs)
	if err != nil {
		t.Fatal(err)
	}
	again, err := invoke("terminal_close", Idem("sess-close-again"), closeArgs)
	var closeOut, closeAgain wv1.SessionResp
	if err == nil {
		err = errors.Join(json.Unmarshal(closed.Result, &closeOut), json.Unmarshal(again.Result, &closeAgain))
	}
	if err != nil || closeOut.Status != "exited" || closeAgain.Status != "exited" {
		t.Fatalf("close is not idempotent or leaves the process live: %+v %+v %v", closeOut, closeAgain, err)
	}
	testkit.Poll(t, 5*time.Second, 100*time.Millisecond, func() bool {
		var state string
		err := AdminDB(t, "spawn_controller").QueryRowContext(t.Context(), `SELECT m.state FROM intents i
			JOIN fsm.machines m ON m.kind=i.kind AND m.id=i.id WHERE i.kind='worker' AND i.space=$1`, scope.Space).Scan(&state)
		return err == nil && state == "idle"
	})
}

func assertSessionRefusals(t *testing.T, scope OwnerSpace, session string,
	invoke func(string, string, string) (thv1.InvokeResp, error)) {
	t.Helper()
	other := OwnerSpace{Owner: "other" + Nonce, Space: EnsureSpace(t, "other"+Nonce, "other-terminal")}
	token := MintRunToken(t, other, Idem("other-job"), Idem("other-run"), scope.Space)
	otherClient := &thv1.Client{T: thv1.HTTP{C: httpapi.NewClientTimeout(ToolURL, token, 5*time.Second)}}
	_, err := otherClient.Invoke(t.Context(), thv1.InvokeReq{Run: Idem("other-run"), Digest: scope.Space,
		Toolset: "terminal", Tool: "terminal_read", Key: Idem("other-read"), Arguments: json.RawMessage(`{"session":"` + session + `"}`)})
	testkit.Deny(t, "adr.terminal-hardening.session-durable", herrors.CodeOf(err) == herrors.CodeForbidden)
	otherSpace := EnsureSpace(t, scope.Owner, "terminal-other-space")
	crossToken := MintRunToken(t, OwnerSpace{Owner: scope.Owner, Space: otherSpace}, Idem("cross-job"), Idem("cross-run"), scope.Space)
	crossClient := &thv1.Client{T: thv1.HTTP{C: httpapi.NewClientTimeout(ToolURL, crossToken, 5*time.Second)}}
	_, err = crossClient.Invoke(t.Context(), thv1.InvokeReq{Run: Idem("cross-run"), Digest: scope.Space,
		Toolset: "terminal", Tool: "terminal_read", Key: Idem("cross-read"), Arguments: json.RawMessage(`{"session":"` + session + `"}`)})
	testkit.Deny(t, "adr.terminal-hardening.session-durable", herrors.CodeOf(err) == herrors.CodeForbidden)
	db := AdminDB(t, "tool_hub")
	var generation string
	if err := db.QueryRowContext(t.Context(), "SELECT generation FROM terminal_sessions WHERE id=$1", session).Scan(&generation); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), "UPDATE terminal_sessions SET generation='stale' WHERE id=$1", session); err != nil {
		t.Fatal(err)
	}
	_, err = invoke("terminal_read", Idem("stale-read"), `{"session":"`+session+`"}`)
	testkit.Deny(t, "adr.terminal-hardening.session-durable", herrors.CodeOf(err) == herrors.CodeStale)
	if _, err := db.ExecContext(t.Context(), "UPDATE terminal_sessions SET generation=$2 WHERE id=$1", session, generation); err != nil {
		t.Fatal(err)
	}
}

func assertSpillContinuation(t *testing.T, invoke func(string, string, string) (thv1.InvokeResp, error)) {
	t.Helper()
	res, err := invoke("terminal_exec", Idem("spill-start"), `{"argv":["python3","-c","print('x'*12500000)"],"workdir":"files","timeout_ms":10000}`)
	if err != nil {
		t.Fatal(err)
	}
	var out wv1.ExecResp
	if err := json.Unmarshal(res.Result, &out); err != nil || out.Status != "exited" {
		t.Fatalf("spill command %+v %v", out, err)
	}
	read := func(offset int, key string) wv1.SessionResp {
		res, err := invoke("terminal_read", key, `{"session":"`+out.Session+`","spill":true,"offset":`+strconv.Itoa(offset)+`,"max_bytes":4}`)
		if err != nil {
			t.Fatal(err)
		}
		var got wv1.SessionResp
		if err := json.Unmarshal(res.Result, &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := read(0, Idem("spill-first")); got.Output != "xxxx" || got.Missed {
		t.Fatalf("spill first bytes %+v", got)
	}
	if got := read(10600000, Idem("spill-gap")); !got.Missed {
		t.Fatalf("evicted spill bytes lack loss marker: %+v", got)
	}
}
