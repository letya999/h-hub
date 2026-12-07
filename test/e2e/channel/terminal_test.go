//go:build hhube2e

package channel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestTerminalExecInWorkspace(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "cap.terminal.exec")
	f := newWorkspaceProof(t, "terminal_"+Nonce)
	f.activate("platform", `{"tools":{"core":["files","ownerreq","terminal"]}}`)
	f.activate("user", `{"grants":{"allow":["tools.use","workspace.read","terminal.exec"]},
		"config":{"approvals":{"mode":"auto"}}}`)
	checks := []workspaceCheck{
		{"terminal_exec", `{"argv":["python3","-c","from pathlib import Path; Path('terminal-proof.txt').write_text('phase 14 durable result')"],"workdir":"files","timeout_ms":3000}`, `"exit_code":0`},
		{"files_read", `{"path":"files/terminal-proof.txt"}`, "phase 14 durable result"},
		{"terminal_exec", `{"argv":["python3","-c","print('a'*40000)"],"timeout_ms":3000}`, `"truncated":true`},
		{"terminal_exec", `{"command":"echo hello-world | python3 -c 'import sys; print(sys.stdin.read().upper())'","timeout_ms":3000}`, "HELLO-WORLD"},
		{"terminal_exec", `{"command":"python3 -c 'print(chr(42)*5)'","timeout_ms":3000}`, "*****"},
		{"terminal_exec", `{"command":"mkdir -p bin && printf '#!/bin/sh\necho tree-from-bin\n' > bin/tree && chmod +x bin/tree && tree","timeout_ms":3000}`, "tree-from-bin"},
	}
	for i, check := range checks {
		f.script(fmt.Sprintf("terminal-%d", i), []workspaceCheck{check})
	}
	act := f.activate("user", `{"grants":{"allow":["tools.use","workspace.read"]}}`)
	f.denyCall(act.Digest, "terminal", "terminal_exec", "cap.terminal.exec")
	f.chat("terminal-off", "list my current tools", "answer: tools [ask,choose,files_list,files_read,files_search]")
}

const terminalApprovalMarker = "phase14-terminal-approval-marker"

type terminalApprovalCase struct {
	mark, args, log, program, key string
}

var (
	terminalShellApproval = terminalApprovalCase{
		mark:    "shell-approve",
		args:    `{"command":"printf 'phase14-terminal-approval-marker' >> terminal-shell-approval.log","workdir":"files","timeout_ms":3000}`,
		log:     "/workspace/files/terminal-shell-approval.log",
		program: `printf 'phase14-terminal-approval-marker' >> terminal-shell-approval.log`,
		key:     "call_14c_shell_approved",
	}
	terminalArgvRefusal = terminalApprovalCase{
		mark:    "argv-deny",
		args:    `{"argv":["python3","-c","open('terminal-argv-refusal.log','a').write('phase14-terminal-approval-marker')"],"workdir":"files","timeout_ms":3000}`,
		log:     "/workspace/files/terminal-argv-refusal.log",
		program: "python3",
	}
	terminalArgvApproval = terminalApprovalCase{
		mark:    "argv-approve",
		args:    `{"argv":["python3","-c","open('terminal-argv-approval.log','a').write('phase14-terminal-approval-marker')"],"workdir":"files","timeout_ms":3000}`,
		log:     "/workspace/files/terminal-argv-approval.log",
		program: "python3",
		key:     "call_14c_argv_approved",
	}
	terminalShellRefusal = terminalApprovalCase{
		mark:    "shell-deny",
		args:    `{"command":"printf 'phase14-terminal-approval-marker' >> terminal-shell-refusal.log","workdir":"files","timeout_ms":3000}`,
		log:     "/workspace/files/terminal-shell-refusal.log",
		program: `printf 'phase14-terminal-approval-marker' >> terminal-shell-refusal.log`,
	}
)

func TestTerminalOwnerApprovalMatrix(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "cap.terminal.exec")
	f := newWorkspaceProof(t, "terminal_approval_"+Nonce)
	f.activate("platform", `{"tools":{"core":["terminal"]}}`)
	f.activate("user", `{"grants":{"allow":["terminal.exec"]},
		"config":{"approvals":{"mode":"ask"}}}`)
	approveTerminal(f, terminalShellApproval)
	denyTerminal(f, terminalArgvRefusal)
	approveTerminal(f, terminalArgvApproval)
	denyTerminal(f, terminalShellRefusal)
}

func denyTerminal(f *workspaceProof, tc terminalApprovalCase) {
	call := workspaceCall{"terminal_exec", tc.args}
	input := f.load(tc.mark, []workspaceStep{
		{Calls: []workspaceCall{call}},
		{ToolResult: `"state":"pending"`, Respond: "waiting for " + tc.mark},
	})
	f.inject(tc.mark, input, 0)
	f.wait(locale.T(locale.EN, "tool.terminal.approve", "program", tc.program, "path", "files"))
	assertNoTerminalFile(f, tc.log, tc.mark+" ran before approval")
	f.inject(tc.mark+"-no", "2", f.cursor)
	f.wait(locale.T(locale.EN, "channel.job-failed", "state", "failed"))
	assertNoTerminalFile(f, tc.log, tc.mark+" ran after refusal")
	verifyTerminalScenario(f.t, workspaceScenarioID(tc.mark))
}

func approveTerminal(f *workspaceProof, tc terminalApprovalCase) {
	call := workspaceCall{"terminal_exec", tc.args}
	const continued = "\n\n[owner request answered: yes]"
	input := f.load(tc.mark, []workspaceStep{
		{Calls: []workspaceCall{call}},
		{ToolResult: `"state":"pending"`, Respond: "waiting for " + tc.mark},
		{Expect: continued, FirstCallID: tc.key, Calls: []workspaceCall{call}},
		{Expect: continued, ToolResult: `"exit_code":0`, Respond: tc.mark + " recorded"},
	})
	f.inject(tc.mark, input, 0)
	f.wait(locale.T(locale.EN, "tool.terminal.approve", "program", tc.program, "path", "files"))
	assertNoTerminalFile(f, tc.log, tc.mark+" ran before approval")
	f.inject(tc.mark+"-yes", "1", f.cursor)
	f.wait(tc.mark + " recorded")
	verifyTerminalScenario(f.t, workspaceScenarioID(tc.mark))
	assertTerminalMarker(f, tc.log, "approved "+tc.mark)
	replayTerminal(f, input, tc)
	assertTerminalMarker(f, tc.log, "replayed "+tc.mark)
}

func assertTerminalMarker(f *workspaceProof, path, what string) {
	f.t.Helper()
	got, err := ExecDocker(f.container(), "cat", path)
	if err != nil || string(got) != terminalApprovalMarker {
		f.t.Fatalf("%s appended %q, want one marker: %v", what, got, err)
	}
}

func assertNoTerminalFile(f *workspaceProof, path, what string) {
	f.t.Helper()
	if out, err := ExecDocker(f.container(), "test", "!", "-e", path); err != nil {
		f.t.Fatalf("%s: %s (%v)", what, out, err)
	}
}

type terminalRunID struct {
	job, run, digest string
}

func replayTerminal(f *workspaceProof, input string, tc terminalApprovalCase) {
	f.t.Helper()
	id := latestTerminalRun(f, input)
	token := MintRunToken(f.t, f.scope, id.job, id.run, id.digest)
	c := thv1.Client{T: thv1.HTTP{C: httpapi.NewClient(ToolURL, token)}}
	res, err := c.Invoke(context.Background(), thv1.InvokeReq{Run: id.run, Digest: id.digest,
		Toolset: "terminal", Tool: "terminal_exec", Arguments: json.RawMessage(tc.args), Key: tc.key})
	if err != nil {
		f.t.Fatalf("replay approved terminal call: %v", err)
	}
	var outcome struct {
		Status   string `json:"status"`
		ExitCode int    `json:"exit_code"`
	}
	if err := json.Unmarshal(res.Result, &outcome); err != nil || outcome.Status != "exited" || outcome.ExitCode != 0 {
		f.t.Fatalf("replay did not return the stored success: %s (%v)", res.Result, err)
	}
}

func latestTerminalRun(f *workspaceProof, input string) terminalRunID {
	f.t.Helper()
	var id terminalRunID
	err := AdminDB(f.t, "task_engine").QueryRowContext(context.Background(), `SELECT r.job, r.id, r.digest
		FROM runs r JOIN jobs j ON j.id=r.job
		WHERE j.owner=$1 AND j.space=$2 AND j.input=$3
		ORDER BY r.created DESC LIMIT 1`, f.scope.Owner, f.scope.Space, input).Scan(&id.job, &id.run, &id.digest)
	if err != nil {
		f.t.Fatalf("successful run identity: %v", err)
	}
	return id
}

func verifyTerminalScenario(t *testing.T, id string) {
	t.Helper()
	res, err := http.Get("http://scripted-model:9000/v1/scenarios/" + id + "/verify")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("scenario not fully consumed: %s", res.Status)
	}
}
