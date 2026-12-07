package v1

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

type GitArchiveLock struct {
	URL       string   `json:"url"`
	Commit    string   `json:"commit"`
	SHA256    string   `json:"sha256"`
	Base      string   `json:"base"`
	BuildArgv []string `json:"build_argv,omitempty"`
}

const GitSourceDir = "/opt/hhub-source"
const MaxGitArchive = 24 << 20

var gitCommit = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
var gitArchivePath = regexp.MustCompile(`^/[A-Za-z0-9][A-Za-z0-9_-]{0,99}/[A-Za-z0-9][A-Za-z0-9_.-]{0,99}/tar\.gz/[0-9a-f]+$`)

func ValidGitCommit(value string) bool { return gitCommit.MatchString(value) }

func (l GitArchiveLock) Validate() error {
	if !ValidGitCommit(l.Commit) || !digestHex.MatchString(l.SHA256) || !ociPin.MatchString(l.Base) {
		return fmt.Errorf("locked Git build needs an exact commit, source digest and base digest")
	}
	u, err := url.Parse(l.URL)
	if err != nil || !gitArchiveURL(u, l.Commit) {
		return fmt.Errorf("source archive must select the locked commit on the Git host")
	}
	if !ValidGitArgv(l.BuildArgv) {
		return fmt.Errorf("build command exceeds its Git argument budget")
	}
	return nil
}

func ValidGitArgv(argv []string) bool {
	if len(argv) > 24 {
		return false
	}
	for _, arg := range argv {
		if arg == "" || len(arg) > 1024 || strings.ContainsRune(arg, '\x00') {
			return false
		}
	}
	return true
}

func ValidGitProgram(argv []string) bool { return fixedProgram(argv) && ValidGitArgv(argv) }

func gitArchiveURL(u *url.URL, commit string) bool {
	return u.Scheme == "https" && u.Host == "codeload.github.com" && u.User == nil && !u.ForceQuery &&
		u.RawQuery == "" && u.Fragment == "" && u.RawPath == "" && gitArchivePath.MatchString(u.Path) &&
		strings.HasSuffix(u.Path, "/"+commit)
}

func (l GitArchiveLock) Key() (string, error) {
	if err := l.Validate(); err != nil {
		return "", err
	}
	raw, err := json.Marshal(l)
	if err != nil {
		return "", fmt.Errorf("encode Git build lock: %w", err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(append([]byte("git-source-template/v1\x00"), raw...))), nil
}

func (l GitArchiveLock) Verify(body []byte) bool {
	return l.SHA256 == fmt.Sprintf("%x", sha256.Sum256(body))
}
