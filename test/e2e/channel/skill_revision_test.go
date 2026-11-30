//go:build hhube2e

package channel

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

const scopedSkill = "shared-name"

func TestSkillRevisionsAreScopedAndPinned(t *testing.T) {
	t.Parallel()
	first, old, digest := skillRevisionSpace(t, "a", "alpha revision")
	second, other, _ := skillRevisionSpace(t, "b", "beta revision")
	checkOwnSkillRevision(first, old, "alpha revision")
	checkOwnSkillRevision(second, other, "beta revision")
	refuseOtherSkillRevision(first, second, other, old)

	start := startPinnedSkill(first, digest, old)
	worker, err := ExecDocker(first.container(), "cat", "/workspace/files/started-skill")
	if err != nil {
		t.Fatal(err)
	}
	assertScopedSkillMount(t, strings.TrimSpace(string(worker)), "/workspace/skills/"+scopedSkill,
		"workspaces/"+first.scope.Space+"/"+thv1.SkillRevisionDirectory+"/"+old)
	doc := scopedSkillDoc("alpha updated")
	next := applyScopedSkillEdit(first, thv1.SkillEdit{Action: "write", Name: scopedSkill,
		BaseRevision: old, Path: thv1.SkillFile, Content: &doc})
	releaseScopedSkill(first, true)
	waitPinnedSkill(t, start)
	checkOwnSkillRevision(first, next, "alpha updated")
	first.script("inactive-skill", []workspaceCheck{{"skills_resource", revisionResource(old), "alpha revision"}})
}

func skillRevisionSpace(t *testing.T, label, marker string) (*workspaceProof, string, string) {
	t.Helper()
	f := newWorkspaceProof(t, "skillrev_"+label+"_"+Nonce)
	f.activate("platform", `{"tools":{"core":["files","ownerreq","skills","terminal"],"extended":[]}}`)
	act := f.activate("user", `{"config":{"approvals":{"mode":"auto"}},"grants":{"allow":["tools.use","workspace.read","workspace.write","skills.read","skills.edit_own","terminal.exec"]}}`)
	doc := scopedSkillDoc(marker)
	base := applyScopedSkillEdit(f, thv1.SkillEdit{Action: "create", Name: scopedSkill, Content: &doc})
	// The real worker waits until the test releases it through the space's writable mount.
	script := `import pathlib, socket, time
release = pathlib.Path("/workspace/files/unblock-skill")
if not release.exists():
    pathlib.Path("/workspace/files/started-skill").write_text(socket.gethostname())
while not release.exists():
    time.sleep(0.05)
print(pathlib.Path("SKILL.md").read_text().splitlines()[-1])
`
	rev := applyScopedSkillEdit(f, thv1.SkillEdit{Action: "write", Name: scopedSkill, Path: "scripts/check.py",
		BaseRevision: base, Content: &script})
	return f, rev, act.Digest
}

func scopedSkillDoc(marker string) string {
	return "---\nname: " + scopedSkill + "\ndescription: Scoped skill revision\n---\n" + marker + "\n"
}

func applyScopedSkillEdit(f *workspaceProof, edit thv1.SkillEdit) string {
	f.t.Helper()
	req := thv1.SkillSourceReq{Space: f.scope.Space, Action: "workspace", Key: Idem(f.scope.Owner, edit.Action, edit.BaseRevision), Edit: &edit}
	resp, err := thv1.ChangeSkillSource(skillOwnerClient(f), f.t.Context(), req)
	if err == nil && resp.Change != nil && resp.Change.Approval && !resp.Change.Applied {
		req.Revision = resp.Change.Revision
		resp, err = thv1.ChangeSkillSource(skillOwnerClient(f), f.t.Context(), req)
	}
	if err != nil || resp.Change == nil || !resp.Change.Applied {
		f.t.Fatalf("owner edit %s: %+v, %v", edit.Action, resp, err)
	}
	return resp.Change.Revision
}

func checkOwnSkillRevision(f *workspaceProof, revision, want string) {
	f.t.Helper()
	f.script("read-execute-"+revision[:12], []workspaceCheck{
		{"files_write", `{"path":"files/unblock-skill","text":"ready"}`, `"ok":true`},
		{"skills_resource", revisionResource(revision), want},
		{"terminal_exec", revisionExec(f.t, revision), want},
	})
	releaseScopedSkill(f, false)
}

func revisionResource(revision string) string {
	return fmt.Sprintf(`{"name":%q,"revision":%q,"path":"SKILL.md"}`, scopedSkill, revision)
}

func revisionExec(t *testing.T, revision string) string {
	t.Helper()
	skill := wv1.SkillRun{Name: scopedSkill, Revision: revision, Script: "scripts/check.py"}
	return scriptedExec(t, wv1.ExecReq{Skill: &skill, TimeoutMS: 25000})
}

func refuseOtherSkillRevision(first, second *workspaceProof, foreign, own string) {
	first.t.Helper()
	stale := locale.T(locale.EN, "err.stale")
	first.script("refuse-other-revision", []workspaceCheck{
		{"skills_resource", revisionResource(foreign), stale},
		{"skills_manage", fmt.Sprintf(`{"action":"edit","name":%q,"base_revision":%q,"path":"SKILL.md","before":"beta","content":"altered"}`, scopedSkill, foreign), stale},
		{"terminal_exec", revisionExec(first.t, foreign), stale},
		{"skills_resource", revisionResource(own), "alpha revision"},
	})
	assertNoTerminalFile(first, "/workspace/skills/../.hhub-revisions/"+foreign+"/SKILL.md", "foreign revision bytes inside runtime")
	assertNoTerminalFile(first, "/workspace/skills/../../"+second.scope.Space+"/skills/"+scopedSkill+"/SKILL.md", "foreign space inside runtime")
	// The same mounted filename still contains this space's bytes.
	assertScopedSkillMount(first.t, first.container(), "/workspace/skills", "workspaces/"+first.scope.Space+"/skills")
	out, err := ExecDocker(first.container(), "cat", "/workspace/skills/"+scopedSkill+"/SKILL.md")
	if err != nil || !strings.Contains(string(out), "alpha revision") || strings.Contains(string(out), "beta revision") {
		first.t.Fatalf("runtime mounted another space's revision: %s (%v)", out, err)
	}
}

func releaseScopedSkill(f *workspaceProof, release bool) {
	f.t.Helper()
	cmd := []string{"rm", "-f"}
	if release {
		cmd = []string{"touch"}
	}
	if _, err := ExecDocker(f.container(), append(cmd, "/workspace/files/unblock-skill")...); err != nil {
		f.t.Fatal(err)
	}
}

func assertScopedSkillMount(t *testing.T, cid, target, subpath string) {
	t.Helper()
	var mounts []struct {
		Source, Target string
		ReadOnly       bool
		VolumeOptions  struct{ Subpath string }
	}
	if err := json.Unmarshal(DockerOutput(t, "inspect", "--format", "{{json .HostConfig.Mounts}}", cid), &mounts); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, m := range mounts {
		if m.Source != StackVolume("hhub-skill-projections") {
			continue
		}
		count++
		if !m.ReadOnly || m.Target != target || m.VolumeOptions.Subpath != subpath {
			t.Fatalf("container has a writable or differently scoped skill mount: %+v", m)
		}
	}
	if count != 1 {
		t.Fatalf("expected one scoped skill mount, got %d", count)
	}
}

type pinnedSkillResult struct {
	result json.RawMessage
	err    error
}

func startPinnedSkill(f *workspaceProof, digest, revision string) <-chan pinnedSkillResult {
	f.t.Helper()
	c, run := probeClient(f.t, f, digest)
	req := thv1.InvokeReq{Run: run, Key: Idem(f.scope.Owner, "pin"), Digest: digest, Toolset: "terminal",
		Tool: "terminal_exec", Arguments: json.RawMessage(revisionExec(f.t, revision))}
	done := make(chan pinnedSkillResult, 1)
	go func() {
		result, err := c.Invoke(f.t.Context(), req)
		done <- pinnedSkillResult{result.Result, err}
	}()
	cid := f.container()
	testkit.Poll(f.t, 12*time.Second, 100*time.Millisecond, func() bool {
		select {
		case result := <-done:
			f.t.Fatalf("old worker finished before release: %s, %v", result.result, result.err)
		default:
		}
		out, err := ExecDocker(cid, "cat", "/workspace/files/started-skill")
		return err == nil && len(out) > 0
	})
	return done
}

func waitPinnedSkill(t *testing.T, done <-chan pinnedSkillResult) {
	t.Helper()
	var result pinnedSkillResult
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case result = <-done:
	case <-timer.C:
		t.Fatal("running worker did not finish after release")
	}
	var out wv1.ExecResp
	if err := json.Unmarshal(result.result, &out); result.err != nil || err != nil ||
		out.TimedOut || out.ExitCode != 0 || strings.TrimSpace(out.Stdout) != "alpha revision" {
		t.Fatalf("old worker did not finish on old files: %+v, %v, %v", out, err, result.err)
	}
}
