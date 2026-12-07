package gates

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const bannedModule = "github.com/letya999/hermes-hub"
const blobLimit = 256 * 1024

// ModuleBan rejects the v0 module in go.mod/go.sum (rule 32).
func ModuleBan(root string) error {
	for _, name := range []string{"go.mod", "go.sum"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("module-ban: read %s: %w", name, err)
		}
		if strings.Contains(string(data), bannedModule) {
			return fmt.Errorf("module-ban: %s references %s", name, bannedModule)
		}
	}
	return nil
}

// BlobSize rejects tracked files over ~256 KB (enforcement.md 7).
// Without a git repo every file under root is checked.
func BlobSize(root string) error {
	files, err := tracked(root)
	if err != nil {
		return err
	}
	if files == nil {
		return walk(root, func(rel string, d fs.DirEntry) error {
			if d.IsDir() {
				return nil
			}
			return sizeCheck(filepath.Join(root, rel), rel)
		})
	}
	for _, rel := range files {
		if strings.HasPrefix(rel, brokenPrefix+"/") {
			continue
		}
		if err := sizeCheck(filepath.Join(root, rel), rel); err != nil {
			return err
		}
	}
	return nil
}

func sizeCheck(abs, rel string) error {
	st, err := os.Stat(abs)
	if os.IsNotExist(err) {
		return nil // tracked but absent locally: nothing to measure
	}
	if err != nil {
		return fmt.Errorf("blob-size: stat %s: %w", rel, err)
	}
	if st.Size() > blobLimit {
		return fmt.Errorf("blob-size: %s is %d bytes, limit %d", rel, st.Size(), blobLimit)
	}
	return nil
}

// tracked lists `git ls-files` paths, or nil when root is not a repo.
func tracked(root string) ([]string, error) {
	if _, err := os.Stat(filepath.Join(root, ".git")); os.IsNotExist(err) {
		return nil, nil
	}
	b, err := exec.Command("git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		return nil, fmt.Errorf("tracked: git ls-files: %w", err)
	}
	var out []string
	for _, p := range strings.Split(string(b), "\x00") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out, nil
}

var fixSubjectRe = regexp.MustCompile(`^fix!?[:(]`)

const ownerPolicyBase = "7fae2ea962834c7af351c2bbcd359a13bea03303"

// FixNeedsTest checks fix commits and the owner decision policy.
func FixNeedsTest(root string) error {
	if _, err := os.Stat(filepath.Join(root, ".git")); !os.IsNotExist(err) {
		return checkRange(root, "", "HEAD")
	}
	if message, err := os.ReadFile(filepath.Join(root, "subject.txt")); err == nil {
		paths, err := os.ReadFile(filepath.Join(root, "files.txt"))
		if err != nil {
			return fmt.Errorf("commit policy fixture: %w", err)
		}
		return checkCommit(root, string(message), strings.Fields(string(paths)), true, false)
	}
	return nil
}

func checkCommit(root, message string, paths []string, ownerRules, merge bool) error {
	subject, _, _ := strings.Cut(strings.TrimSpace(message), "\n")
	if !merge && fixSubjectRe.MatchString(subject) && !slices.ContainsFunc(paths, func(p string) bool { return strings.HasSuffix(p, "_test.go") }) {
		return fmt.Errorf("fix-needs-test: %q changes no *_test.go", subject)
	}
	if ownerRules && slices.ContainsFunc(paths, steeringPath) {
		return checkOwnerDecision(root, message, paths)
	}
	return nil
}

func steeringDoc(path string) bool {
	return path == "AGENTS.md" || path == "docs/vision.md" || strings.HasPrefix(path, "adr/")
}

func steeringPath(path string) bool {
	switch path {
	case ".golangci.yml", ".gitleaks.toml", "justfile", ".github/CODEOWNERS", ".github/ci-paths.yml":
		return true
	}
	return steeringDoc(path) || slices.ContainsFunc([]string{"tools/gates/", "tools/archtest/", "tools/ci/", ".githooks/", ".github/workflows/"}, func(prefix string) bool {
		return strings.HasPrefix(path, prefix)
	})
}

func checkOwnerDecision(root, message string, paths []string) error {
	docs := slices.ContainsFunc(paths, steeringDoc)
	for _, path := range paths {
		if docs && strings.HasSuffix(path, ".go") || !policyCompanion(path) {
			return fmt.Errorf("owner-decision: keep policy changes separate from %s", path)
		}
	}
	cmd := exec.Command("git", "-C", root, "interpret-trailers", "--parse")
	cmd.Stdin = strings.NewReader(message)
	trailers, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("owner-decision: parse commit trailers: %w", err)
	}
	for line := range strings.Lines(string(trailers)) {
		key, value, _ := strings.Cut(line, ":")
		if strings.EqualFold(key, "Owner-Decision") && strings.TrimSpace(value) != "" {
			return nil
		}
	}
	return fmt.Errorf("owner-decision: policy changes require an Owner-Decision trailer")
}

func policyCompanion(path string) bool {
	if path == "" || steeringPath(path) || strings.HasPrefix(path, brokenPrefix+"/") {
		return true
	}
	return strings.HasSuffix(path, ".md") && (!strings.Contains(path, "/") || strings.HasPrefix(path, "docs/") ||
		strings.HasPrefix(path, "services/") && strings.Count(path, "/") == 2 && strings.HasSuffix(path, "/README.md"))
}

func checkStaged(root, msgFile string) error {
	if !filepath.IsAbs(msgFile) {
		msgFile = filepath.Join(root, msgFile)
	}
	message, err := os.ReadFile(msgFile)
	if err != nil {
		return fmt.Errorf("commit policy message: %w", err)
	}
	if strings.TrimSpace(string(message)) == "" {
		return fmt.Errorf("commit policy message has no subject")
	}
	paths, err := gitOut(root, "diff", "--cached", "--name-only", "--no-renames", "-z")
	if err == nil && paths == "" {
		_, paths, err = commitInfo(root, "HEAD")
	}
	if err != nil {
		return err
	}
	return checkCommit(root, string(message), strings.Split(paths, "\x00"), true, false)
}

// checkRange retains the fix rule for older history and applies owner policy
// to changes after the published Phase 18 hook migration.
func checkRange(root, base, head string) error {
	revs := []string{"--max-count=1", head}
	if base != "" {
		revs = []string{base + ".." + head}
	} else if _, err := gitOut(root, "rev-parse", "--verify", "origin/main"); err == nil {
		revs = []string{"origin/main.." + head}
	}
	commits, err := gitOut(root, append([]string{"rev-list", "--parents"}, revs...)...)
	if err != nil {
		return err
	}
	newCommits := commits
	if _, err := gitOut(root, "rev-parse", "--verify", ownerPolicyBase+"^{commit}"); err == nil {
		newCommits, err = gitOut(root, "rev-list", head, "^"+ownerPolicyBase)
		if err != nil {
			return err
		}
	}
	for line := range strings.Lines(commits) {
		parents := strings.Fields(line)
		rev, merge := parents[0], len(parents) > 2
		message, files, err := commitInfo(root, rev)
		if err != nil {
			return err
		}
		if err := checkCommit(root, message, strings.Split(files, "\x00"), strings.Contains(newCommits, rev), merge); err != nil {
			return fmt.Errorf("commit %s: %w", rev, err)
		}
	}
	return nil
}

func commitInfo(root, rev string) (string, string, error) {
	out, err := gitOut(root, "show", "--no-show-signature", "--format=%B%x00", "--diff-merges=combined", "--name-only", "--no-renames", "-z", rev)
	if err != nil {
		return "", "", err
	}
	message, paths, ok := strings.Cut(out, "\x00")
	if !ok {
		return "", "", fmt.Errorf("commit policy: missing message separator for %s", rev)
	}
	return message, strings.TrimPrefix(paths, "\x00\n"), nil
}

func gitOut(root string, args ...string) (string, error) {
	b, err := exec.Command("git", append([]string{"-C", root}, args...)...).Output()
	if err != nil {
		return "", fmt.Errorf("fix-needs-test: git %s: %w", args[0], err)
	}
	return string(b), nil
}
