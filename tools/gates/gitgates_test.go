package gates

import (
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// commitMsgFile is the prepared commit message git handed to
// .githooks/commit-msg, forwarded by `just check-commit`. Empty means a
// normal test run, where the branch range is verified instead.
var commitMsgFile = flag.String("commit-msg", "",
	"prepared commit message file (set by .githooks/commit-msg)")

var commitBase = flag.String("commit-base", "", "base commit for checking the CI range")
var commitHead = flag.String("commit-head", "", "head commit for checking the CI range")

func TestFixNeedsTestCommit(t *testing.T) {
	t.Parallel()
	if *commitMsgFile != "" {
		checkExpectedRefusal(t, checkStaged(repoRoot(t), *commitMsgFile), "")
	}
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	out, err := exec.Command("git",
		append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeFile(t *testing.T, dir, rel string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// gitRepo builds a scratch repo, pins refs/remotes/origin/main on the
// seed commit, and returns it with a helper committing the given files
// under one subject.
func gitRepo(t *testing.T) (dir string, commit func(subject string, files ...string)) {
	t.Helper()
	dir = t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	commit = func(subject string, files ...string) {
		t.Helper()
		for _, f := range files {
			writeFile(t, dir, f)
			gitRun(t, dir, "add", f)
		}
		gitRun(t, dir, "-c", "user.email=t@t", "-c", "user.name=t",
			"commit", "-qm", subject)
	}
	commit("chore: seed", "seed.txt")
	gitRun(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	return dir, commit
}

func TestFixNeedsTestRange(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		subject string
		files   []string
		refusal string
	}{
		{"fix(x): repair", []string{"x.go"}, "fix-needs-test"},
		{"fix(x): repair", []string{"x.go", "x_test.go"}, ""},
		{"fix(x)!: repair", []string{"x.go"}, "fix-needs-test"},
		{"fix!: repair", []string{"x.go", "x_test.go"}, ""},
	} {
		t.Run(tc.subject+"/"+tc.refusal, func(t *testing.T) {
			t.Parallel()
			dir, commit := gitRepo(t)
			commit("feat(x): add code", "before.go")
			commit(tc.subject, tc.files...)
			commit("docs(y): note", "after.go")
			checkExpectedRefusal(t, FixNeedsTest(dir), tc.refusal)
		})
	}
	t.Run("skips merge commits", func(t *testing.T) {
		t.Parallel()
		dir, commit := gitRepo(t)
		commit("feat(x): base", "x.go")
		gitRun(t, dir, "checkout", "-q", "-b", "side")
		commit("feat(y): side work", "y.go")
		gitRun(t, dir, "checkout", "-q", "main")
		gitRun(t, dir, "-c", "user.email=t@t", "-c", "user.name=t",
			"merge", "--no-ff", "-m", "fix: merge side", "side")
		checkExpectedRefusal(t, FixNeedsTest(dir), "")
		gitRun(t, dir, "checkout", "-q", "-b", "policy-side")
		commit("feat: side work", "side.go")
		gitRun(t, dir, "checkout", "-q", "main")
		gitRun(t, dir, "-c", "user.email=t@t", "-c", "user.name=t", "merge", "--no-ff", "--no-commit", "policy-side")
		commit("ci: merge policy", ".githooks/pre-push")
		checkExpectedRefusal(t, FixNeedsTest(dir), "require an Owner-Decision trailer")
		gitRun(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
		checkExpectedRefusal(t, checkRange(dir, "HEAD^", "HEAD"), "require an Owner-Decision trailer")
		checkExpectedRefusal(t, checkRange(dir, "HEAD^", "HEAD^2"), "")
	})
}

func TestCommitPolicyStaged(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, message, refusal string
		files                  []string
	}{
		{"testless fix", "fix(x): repair", "fix-needs-test", []string{"x.go"}},
		{"fix with regression", "fix(x): repair", "", []string{"x.go", "x_test.go"}},
		{"non-fix", "feat(x): add code", "", []string{"x.go"}},
		{"owner ADR", "docs: approve\n\nOwner-Decision: 2026-12-07", "", []string{"adr/decision with spaces.md"}},
		{"mixed ADR", "docs: approve\n\nOwner-Decision: 2026-12-07", "keep policy changes separate", []string{"adr/decision with spaces.md", "x.go"}},
		{"mixed ADR and migration", "docs: approve\n\nOwner-Decision: 2026-12-07", "keep policy changes separate", []string{"adr/decision.md", "services/service/migrations/0001.sql"}},
		{"mixed ADR and agent skill", "docs: approve\n\nOwner-Decision: 2026-12-07", "keep policy changes separate", []string{"adr/decision.md", "services/tool-hub/internal/svc/platform/skills/hhub-connectors/SKILL.md"}},
		{"mixed gate and product", "ci: change\n\nOwner-Decision: 2026-12-07", "keep policy changes separate", []string{"tools/gates/gate.go", "x.go"}},
		{"gate without trailer", "ci: change\n\nOwner-Decision: body only\n\nMore prose.", "require an Owner-Decision trailer", []string{".githooks/pre-push"}},
		{"root files cannot override repo policy", "ci: change", "keep policy changes separate", []string{".githooks/pre-push", "subject.txt", "files.txt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, commit := gitRepo(t)
			for _, path := range tc.files {
				writeFile(t, dir, path)
				gitRun(t, dir, "add", "--", path)
			}
			msg := filepath.Join(dir, "MSG")
			if err := os.WriteFile(msg, []byte(tc.message+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			checkExpectedRefusal(t, checkStaged(dir, msg), tc.refusal)
			commit(tc.message, tc.files...)
			checkExpectedRefusal(t, FixNeedsTest(dir), tc.refusal)
		})
	}
}

func checkExpectedRefusal(t *testing.T, err error, refusal string) {
	t.Helper()
	if refusal == "" && err != nil || refusal != "" && (err == nil || !strings.Contains(err.Error(), refusal)) {
		t.Fatalf("got %v, expected refusal %q", err, refusal)
	}
}
