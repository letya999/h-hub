package v1

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"strings"
)

const BundleDir = "/opt/hhub-bundle"
const MaxBundleArchive = 16 << 20

// MCPBInput is the reviewed runtime launch declared by an MCPB manifest.
type MCPBInput struct {
	Runtime   string            `json:"runtime"`
	Entry     string            `json:"entry"`
	Args      []string          `json:"args,omitempty"`
	SecretEnv map[string]string `json:"secret_env,omitempty"`
	PythonLib bool              `json:"python_lib,omitempty"`
}

var mcpbFieldName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)

var mcpbMember = regexp.MustCompile(`^[a-zA-Z0-9_@.()+ -][a-zA-Z0-9_@.()/+ -]{0,511}$`)

func ValidBundlePath(name string) bool {
	return fs.ValidPath(name) && name != "." && mcpbMember.MatchString(name)
}

func (l PackageLock) validateBundle() error {
	u, err := url.Parse(l.URL)
	if err != nil || !bundleURL(u) || len(l.URL) > 1024 || l.Git != nil ||
		!digestHex.MatchString(l.SHA256) || !ociPin.MatchString(l.Base) {
		return fmt.Errorf("MCPB requires a pinned HTTPS artifact and base image")
	}
	if len(l.MCPB.Program()) == 0 {
		return fmt.Errorf("MCPB requires a reviewed runtime and entry point")
	}
	return l.MCPB.validateEnvironment()
}

func bundleURL(u *url.URL) bool {
	return u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && !u.ForceQuery &&
		u.Fragment == "" && path.Clean(u.Path) == u.Path
}

func (b MCPBInput) Program() []string {
	if !ValidBundlePath(b.Entry) || len(b.Args) > 32 {
		return nil
	}
	for _, arg := range b.Args {
		if len(arg) > 1024 || strings.ContainsAny(arg, "${}\x00\r\n") {
			return nil
		}
	}
	entry := BundleDir + "/" + b.Entry
	switch b.Runtime {
	case "binary":
		return append([]string{entry}, b.Args...)
	case "node":
		return append([]string{"node", entry}, b.Args...)
	case "python":
		return append([]string{"python3", entry}, b.Args...)
	default:
		return nil
	}
}

func (b MCPBInput) validateEnvironment() error {
	if len(b.SecretEnv) > 8 || b.PythonLib && b.Runtime != "python" {
		return fmt.Errorf("unsupported MCPB environment")
	}
	for name, field := range b.SecretEnv {
		if !ValidEnvName(name) || name == "PYTHONPATH" || !mcpbFieldName.MatchString(field) {
			return fmt.Errorf("invalid MCPB credential placeholder")
		}
	}
	return nil
}

func (l PackageLock) bundleKey() string {
	if l.validateBundle() != nil {
		return ""
	}
	raw, err := json.Marshal(l)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(append([]byte(BundleDir+"\x00"), raw...)))
}
