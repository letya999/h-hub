//go:build hhube2e

package channel

import (
	"context"
	"testing"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/shared/locale"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestPhase13HarnessSkills(t *testing.T) {
	t.Parallel()
	f := newWorkspaceProof(t, "skillorigin_"+Nonce)
	f.activate("platform", `{"tools":{"core":["ownerreq","skills"],"extended":[]}}`)
	applyHarnessSkill(f, sv1.SkillSourceReq{Action: "install", Source: "harness-bundled", Folder: "apple/imessage"})
	f.script("bundled-default-off", []workspaceCheck{
		{"skills_read", `{"name":"imessage"}`, locale.T(locale.EN, "err.not-found")},
	})
	cid := f.container()
	applyHarnessSkill(f, sv1.SkillSourceReq{Action: "harness-on"})
	input := f.load("bundled-on", []workspaceStep{
		{SystemHas: []string{"imessage"}, Calls: []workspaceCall{{"skills_read", `{"name":"imessage"}`}}},
		{ToolResult: "imsg CLI", Respond: "bundled package available"},
	})
	f.chat("bundled-on", input, "bundled package available")
	applyHarnessSkill(f, sv1.SkillSourceReq{Action: "harness-off"})
	input = f.load("bundled-off-again", []workspaceStep{
		{SystemLacks: []string{"imessage"}, Calls: []workspaceCall{{"skills_read", `{"name":"imessage"}`}}},
		{ToolResult: locale.T(locale.EN, "err.not-found"), Respond: "bundled package removed"},
	})
	f.chat("bundled-off-again", input, "bundled package removed")
	if f.container() != cid {
		t.Fatal("live source switch replaced the runtime")
	}
}

func applyHarnessSkill(f *workspaceProof, req sv1.SkillSourceReq) {
	f.t.Helper()
	req.Space = f.scope.Space
	if _, err := sv1.ChangeSkillSource(SpawnClient(f.t, f.scope), context.Background(), req); err != nil {
		f.t.Fatalf("harness source %s: %v", req.Action, err)
	}
}
