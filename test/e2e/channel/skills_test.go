//go:build hhube2e

package channel

import (
	"strings"
	"testing"
	"time"

	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestSkillsLiveCatalog(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.agent-skills.live-publication", "cap.skills.read", "cap.skills.edit_own", "sys.skill-showcase", "sys.skill-scan", "sys.skill-catalog")
	f := newWorkspaceProof(t, "skills_"+Nonce)
	f.activate("platform", `{"tools":{"core":["files","ownerreq","skills"],"extended":[]}}`)
	f.activate("user", `{"config":{"approvals":{"mode":"auto"}},
		"grants":{"allow":["tools.use","workspace.read","workspace.write","skills.read","skills.edit_own"]}}`)
	input := f.load("platform-skill", []workspaceStep{{SystemHas: []string{"hhub-platform"},
		Calls: []workspaceCall{{"skills_read", `{"name":"hhub-platform"}`}}},
		{ToolResult: locale.T(locale.EN, "tool.skills.guide-ask"), Respond: "platform ready"}})
	f.chat("platform-skill", input, "platform ready")
	cid := f.container()
	doc := `---\nname: notes\ndescription: Find the weekly report\n---\n# saved note\n`
	f.script("skill-writes", []workspaceCheck{
		{"skills_manage", `{"action":"create","name":"notes","content":"` + doc + `"}`, `"applied":true`},
		{"skills_manage", `{"action":"create","name":"bad-note","content":"---\nname: bad-note\ndescription: Bad import\n---\npassword` + " = " + `example-only-value\n"}`, `"rule":"secret-like"`},
		{"files_write", `{"path":"skills/notes/SKILL.md","text":"ordinary write"}`, locale.T(locale.EN, "err.workspace-read-only")},
	})
	testkit.Deny(t, "sys.skill-scan", checkSkillDocument(f, cid))
	input = f.load("live-skill", []workspaceStep{{SystemHas: []string{"Find the weekly report"}, SystemLacks: []string{"# saved note"},
		Calls: []workspaceCall{{"skills_search", `{"query":"weekly report"}`}}},
		{ToolResult: "Find the weekly report", Calls: []workspaceCall{{"skills_read", `{"name":"notes"}`}}},
		{ToolResult: "# saved note", Respond: "live catalog checked"}})
	f.chat("live-skill", input, "live catalog checked")
	updateLiveSkill(f, cid)
	sameRuntime := cid == f.container()
	testkit.Deny(t, "sys.skill-catalog", sameRuntime)
	testkit.Deny(t, "adr.agent-skills.live-publication", sameRuntime)
	_, err := ExecDocker(cid, "touch", "/workspace/skills/notes/runtime-write")
	testkit.Deny(t, "sys.skill-showcase", err != nil)
	checkSkillGrants(f)
}

func updateLiveSkill(f *workspaceProof, cid string) {
	f.t.Helper()
	base, err := ExecDocker(cid, "cat", "/workspace/skills/notes/.hhub-revision")
	if err != nil {
		f.t.Fatal(err)
	}
	f.script("update-skill", []workspaceCheck{
		{"skills_manage", `{"action":"edit","name":"notes","path":"SKILL.md","base_revision":"` +
			strings.TrimSpace(string(base)) + `","before":"saved note","content":"released note"}`, `"applied":true`},
	})
	f.script("activate-updated-skill", []workspaceCheck{
		{"skills_read", `{"name":"notes"}`, "# released note"},
	})
}

func checkSkillDocument(f *workspaceProof, cid string) bool {
	f.t.Helper()
	testkit.Poll(f.t, 8*time.Second, 100*time.Millisecond, func() bool {
		data, err := ExecDocker(cid, "cat", "/workspace/skills/notes/SKILL.md")
		return err == nil && strings.Contains(string(data), "# saved note")
	})
	return true
}

func checkSkillGrants(f *workspaceProof) {
	f.t.Helper()
	act := f.activate("user", `{"grants":{"allow":["tools.use","workspace.read","workspace.write","persona.edit_own"]}}`)
	f.denyCall(act.Digest, "skills", "skills_manage", "cap.skills.edit_own")
	f.denyCall(act.Digest, "skills", "skills_read", "cap.skills.read")
}
