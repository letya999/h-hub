package v1

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
)

var toolName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

func ValidToolName(name string) bool { return toolName.MatchString(name) }

func (r Recipe) ToolMapping(target string) map[string]string {
	out := make(map[string]string, len(r.Tools))
	for name := range r.Tools {
		out[ConnectorToolName(target, name)] = name
	}
	return out
}

func ConnectorTarget(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func ConnectorToolName(target, tool string) string {
	name := "conn_" + target + "_" + tool
	if ValidToolName(name) {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	return fmt.Sprintf("conn__%s_%x", target[:min(len(target), 18)], sum[:18])
}

func (r Recipe) Compatible() bool {
	if r.Access != nil {
		return r.OAuth == nil && r.Access.Valid() && r.compatibleAccess()
	}
	if len(r.SecretFields) > 0 {
		return false
	}
	if r.OAuth != nil {
		return r.Executor == "remote-mcp" && r.RemoteURL == r.OAuth.Resource
	}
	for _, host := range r.Hosts {
		h := strings.TrimPrefix(strings.ToLower(host), ".")
		if h != "localhost" && h != "127.0.0.1" && h != "::1" {
			return false
		}
	}
	return true
}

func (r Recipe) compatibleAccess() bool {
	if r.Access.RemoteEndpoint == "" {
		return r.Executor == "mcp" && (r.PeerEnv != "" || r.Access.PeerFileEnv != "") && r.RemoteURL == ""
	}
	return r.Executor == "remote-mcp" && r.RemoteURL == r.Access.RemoteEndpoint && r.PeerEnv == ""
}

func (r Recipe) CompatibilityReason() string {
	if r.Compatible() {
		return ""
	}
	return "network access has no reviewed executor"
}
