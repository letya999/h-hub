//go:build hhube2e

package disrupt

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestFrozenTerminalSessionSurvivesToolHubRestart(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.terminal-hardening.session-durable")
	owner := "freeze_restart_" + Nonce
	scope := OwnerSpace{Owner: owner, Space: EnsureSpace(t, owner, "freeze-restart")}
	invoke := frozenSessionTool(t, scope)
	var shell wv1.ExecResp
	invoke("terminal_exec", "open", wv1.ExecReq{
		Argv: []string{"bash"}, Workdir: "files", Pty: true, TimeoutMS: 30000, YieldMS: 1,
	}, &shell)
	if shell.Session == "" || shell.Status != "running" {
		t.Fatalf("interactive shell not running: %+v", shell)
	}
	var state wv1.SessionResp
	invoke("terminal_write", "set-marker", wv1.WriteReq{
		Session: shell.Session, Data: "export FROZEN_MARKER=retained\n", YieldMS: 300,
	}, &state)
	freezeTerminalSession(t, shell.Session)
	if err := testkit.NewDocker(t).Restart(t.Context(), StackContainer("tool-hub")); err != nil {
		t.Fatal(err)
	}
	health := httpapi.NewClientTimeout(ToolURL, "", time.Second)
	testkit.Poll(t, 12*time.Second, 100*time.Millisecond, func() bool {
		return health.Do(t.Context(), http.MethodGet, "/healthz", nil, nil) == nil
	})
	invoke("terminal_write", "read-marker", wv1.WriteReq{
		Session: shell.Session, Data: "printf 'state:%s:%s\\n' \"$FROZEN_MARKER\" \"$PWD\"\n", YieldMS: 300,
	}, &state)
	if state.Status != "running" || !strings.Contains(state.Output, "state:retained:/workspace/files") {
		t.Fatalf("shell state did not survive freeze and restart: %+v", state)
	}
	invoke("terminal_close", "close", wv1.CloseReq{Session: shell.Session}, &state)
}

func frozenSessionTool(t *testing.T, scope OwnerSpace) func(string, string, any, any) {
	digest := activateFaultTerminal(t, scope)
	return func(tool, mark string, args, out any) {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		run := Idem("freeze-restart-run", mark)
		token := MintRunToken(t, scope, Idem("freeze-restart-job", mark), run, digest)
		client := &thv1.Client{T: thv1.HTTP{C: httpapi.NewClientTimeout(ToolURL, token, 15*time.Second)}}
		res, err := client.Invoke(t.Context(), thv1.InvokeReq{Run: run, Digest: digest, Toolset: "terminal",
			Tool: tool, Key: Idem("freeze-restart", mark), Arguments: raw})
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		if err := json.Unmarshal(res.Result, out); err != nil {
			t.Fatalf("decode %s: %v", tool, err)
		}
	}
}

func freezeTerminalSession(t *testing.T, session string) {
	t.Helper()
	ctx := t.Context()
	var worker, generation string
	if err := AdminDB(t, "tool_hub").QueryRowContext(ctx,
		"SELECT worker,generation FROM terminal_sessions WHERE id=$1", session).Scan(&worker, &generation); err != nil {
		t.Fatal(err)
	}
	rows, err := testkit.NewDocker(t).List(ctx, "hhub.generation="+generation)
	if err != nil || len(rows) != 1 {
		t.Fatalf("session worker generation found %d containers: %v", len(rows), err)
	}
	if _, err := AdminDB(t, "spawn_controller").ExecContext(ctx, `UPDATE fsm.machines
		SET deadline_at=deadline_at-interval '3 minutes'
		WHERE kind='worker' AND state='leased' AND id=$1`, worker); err != nil {
		t.Fatal(err)
	}
	testkit.Poll(t, 10*time.Second, 200*time.Millisecond, func() bool {
		state, err := ExecDocker(StackContainer("spawn-controller"), "cat",
			"/run/hhub-cgroup/docker/"+rows[0].ID+"/cgroup.freeze")
		return err == nil && strings.TrimSpace(string(state)) == "1"
	})
}
