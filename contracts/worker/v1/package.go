package v1

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// PackageLock identifies reviewed artifact bytes and their build base.
type PackageLock struct {
	URL    string         `json:"url"`
	SHA256 string         `json:"sha256"`
	Base   string         `json:"base"`
	Git    *GitBuildInput `json:"git,omitempty"`
	MCPB   *MCPBInput     `json:"mcpb,omitempty"`
}

type GitBuildInput struct {
	Commit    string   `json:"commit"`
	BuildArgv []string `json:"build_argv,omitempty"`
}

func (l PackageLock) GitArchive() (GitArchiveLock, bool) {
	if l.Git == nil {
		return GitArchiveLock{}, false
	}
	return GitArchiveLock{URL: l.URL, SHA256: l.SHA256, Base: l.Base, Commit: l.Git.Commit, BuildArgv: l.Git.BuildArgv}, true
}

func (l PackageLock) Validate() error {
	if l.MCPB != nil {
		return l.validateBundle()
	}
	if git, ok := l.GitArchive(); ok {
		return git.Validate()
	}
	_, err := l.Wheel()
	return err
}

var wheelPath = regexp.MustCompile(`^/packages/[a-zA-Z0-9_./-]+/[a-zA-Z0-9_.-]+\.whl$`)

func (l PackageLock) Wheel() (string, error) {
	u, err := url.Parse(l.URL)
	if err != nil || len(l.URL) > 400 || !wheelURL(u) {
		return "", fmt.Errorf("package lock needs an exact PyPI wheel URL")
	}
	if !digestHex.MatchString(l.SHA256) || !ociPin.MatchString(l.Base) {
		return "", fmt.Errorf("package lock needs exact wheel and base digests")
	}
	return path.Base(u.Path), nil
}

func wheelURL(u *url.URL) bool {
	return u.Scheme == "https" && u.Host == "files.pythonhosted.org" && u.User == nil && !u.ForceQuery &&
		u.RawQuery == "" && u.Fragment == "" && wheelPath.MatchString(u.Path) && path.Clean(u.Path) == u.Path
}
func (l PackageLock) Key() string {
	if l.MCPB != nil {
		return l.bundleKey()
	}
	if git, ok := l.GitArchive(); ok {
		key, err := git.Key()
		if err != nil {
			return ""
		}
		return key
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(l.URL+"\x00"+l.SHA256+"\x00"+l.Base)))
}

func (l PackageLock) Verify(body []byte) bool {
	return l.SHA256 == fmt.Sprintf("%x", sha256.Sum256(body))
}

const BuiltPackageRepo = "docker.io/hhub-packages/worker@"

func BuiltPackage(ref string) bool { return strings.HasPrefix(ref, BuiltPackageRepo) }
