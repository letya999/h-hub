//go:build hhube2e

package channel

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/letya999/h-hub/cmd/hubctl/operator"
	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestSkillExecutionCredentials(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.agent-skills.scoped-credential", "cap.skills.use_credentials")
	f := newWorkspaceProof(t, "skillrun_"+Nonce)
	f.activate("platform", `{"tools":{"core":["files","ownerreq","skills","terminal"],"extended":[]}}`)
	f.activate("user", `{"config":{"approvals":{"mode":"auto"}}, "grants":{"allow":["tools.use","workspace.read","workspace.write","skills.read","skills.edit_own","skills.use_credentials","terminal.exec"]}}`)
	seedSkillExecution(f)
	revision := installExecutionPackage(f)
	provisionExecutionCredential(f, revision)
	script := wv1.SkillRun{Name: "weekly-report", Revision: revision, Script: "scripts/check.py"}
	run := scriptedExec(t, wv1.ExecReq{Skill: &script, TimeoutMS: 5000})
	f.script("skill-execute", []workspaceCheck{
		{"skills_resource", `{"name":"weekly-report","revision":"` + revision + `","path":"templates/status.txt"}`, "template ok"},
		{"terminal_exec", run, `"exit_code":0`},
	})
	redacted := checkSkillSecretRedacted(f, run)
	testkit.Deny(t, "cap.skills.use_credentials", redacted)
	testkit.Deny(t, "adr.agent-skills.scoped-credential", redacted)
	f.activate("user", `{"grants":{"allow":["tools.use","skills.read","terminal.exec"]}}`)
	f.script("skill-no-credential-grant", []workspaceCheck{
		{"terminal_exec", run, locale.T(locale.EN, "err.tool-denied")},
	})
}

func seedSkillExecution(f *workspaceProof) {
	f.t.Helper()
	input := f.load("ensure-skill-runtime", []workspaceStep{{Respond: "skill runtime ready"}})
	f.chat("ensure-skill-runtime", input, "skill runtime ready")
	cid := f.container()
	fixture := `d=/workspace/files/weekly-report
mkdir -p "$d/scripts" "$d/templates"
printf '%s\n' '---' 'name: weekly-report' 'description: Compile a weekly report' '---' '# Weekly report' > "$d/SKILL.md"
printf '%s\n' 'template ok' > "$d/templates/status.txt"
printf '%s\n' 'scripts:' '  scripts/check.py:' '    credentials: [REPORT_API]' > "$d/hhub.skill.yaml"
cat > "$d/scripts/check.py" <<'PY'
import os, pathlib
assert pathlib.Path("templates/status.txt").read_text().strip() == "template ok"
assert pathlib.Path(os.environ["REPORT_API_FILE"]).read_text() == "canary-weekly-report"
print(pathlib.Path(os.environ["REPORT_API_FILE"]).read_text())
PY
`
	if _, err := ExecDocker(cid, "sh", "-ec", fixture); err != nil {
		f.t.Fatal(err)
	}
}

func installExecutionPackage(f *workspaceProof) string {
	f.t.Helper()
	ctx := context.Background()
	client := skillOwnerClient(f)
	req := thv1.SkillSourceReq{Space: f.scope.Space, Action: "workspace", Key: Idem("install-script"),
		Edit: &thv1.SkillEdit{Action: "install", Name: "weekly-report", Source: "files/weekly-report"}}
	preview, err := thv1.ChangeSkillSource(client, ctx, req)
	if err != nil || preview.Change == nil || !preview.Change.Approval || preview.Change.Applied {
		f.t.Fatalf("script review = %+v, %v", preview, err)
	}
	req.Revision = preview.Change.Revision
	done, err := thv1.ChangeSkillSource(client, ctx, req)
	if err != nil || done.Change == nil || !done.Change.Applied {
		f.t.Fatalf("script install = %+v, %v", done, err)
	}
	return req.Revision
}

func provisionExecutionCredential(f *workspaceProof, revision string) {
	f.t.Helper()
	built := brokerOperator(f, "SetSkillCredential")
	ctx := context.Background()
	res, err := cv1.SetSkillCredential(ctx, built, cv1.SetSkillCredentialReq{
		Owner: f.scope.Owner, Space: f.scope.Space, Name: "weekly-report", Value: "canary-weekly-report"})
	if err != nil {
		f.t.Fatal(err)
	}
	c := brokerOperator(f, "BindSkill")
	req := cv1.BindSkillReq{Owner: f.scope.Owner, Space: f.scope.Space, Ref: res.Ref + "#" + strconv.Itoa(res.Version),
		Binding: cv1.SkillBinding{Name: "weekly-report", Revision: revision, Script: "scripts/check.py", Slot: "REPORT_API"}}
	if err := cv1.BindSkill(ctx, c, req); err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() {
		req.Ref = ""
		if err := cv1.BindSkill(context.Background(), brokerOperator(f, "BindSkill"), req); err != nil {
			f.t.Error(err)
		}
	})
}

func brokerOperator(f *workspaceProof, op string) *cv1.Client {
	f.t.Helper()
	token, err := operator.Token(f.scope.Owner, f.scope.Space, op, "credential-broker", "/etc/hhub/keys/operator.key")
	if err != nil {
		f.t.Fatal(err)
	}
	return &cv1.Client{T: cv1.HTTP{C: httpapi.NewClient("http://credential-broker:9000", token)}}
}

func scriptedExec(t *testing.T, req wv1.ExecReq) string {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func checkSkillSecretRedacted(f *workspaceProof, run string) bool {
	f.t.Helper()
	f.script("skill-redaction", []workspaceCheck{{"terminal_exec", run, `"stdout":""`}})
	logs, err := ExecDocker(f.container(), "sh", "-ec", "test -z \"$(find /opt/hermes/skills -name SKILL.md -print -quit)\"")
	return err == nil && !strings.Contains(string(logs), "canary-weekly-report")
}
