package v1

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

var toolName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

func ValidToolName(name string) bool { return toolName.MatchString(name) }

func (r Recipe) ToolMapping(target string) map[string]string {
	out := make(map[string]string, len(r.Inventory.Tools))
	for name := range r.Inventory.Tools {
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
	if OriginPending(r) {
		_, err := BindRecipeOrigin(r, "https://connector"+cmp.Or(r.Network.Origin.Suffix, ".invalid"))
		return err == nil
	}
	executor := r.Executor()
	if !r.validLaunch(executor) || !r.supportedAccount() || !validLaunchEnvironment(r, executor) || !validDescriptions(r) ||
		!validLaunchHosts(r.Network.Hosts) {
		return false
	}
	if access := r.Access(); access != nil {
		return access.Valid() && r.compatibleAccess(executor, access)
	}
	if oauth := r.OAuth(); oauth != nil {
		return executor == "remote-mcp" && r.Source.Endpoint == oauth.Resource && ev1.OAuthConnectorAccess(*oauth).Valid()
	}
	return true
}

// validLaunchHosts admits only lease-ready host:port entries: what the review shows is what the proxy enforces.
func validLaunchHosts(hosts []string) bool {
	return len(hosts) <= 64 && !slices.ContainsFunc(hosts, func(host string) bool {
		_, _, ok := ev1.SplitLeaseHost(host)
		return !ok
	})
}

func validLaunchEnvironment(r Recipe, executor string) bool {
	return len(r.Launch.Environment) == 0 || executor == "mcp" &&
		wv1.ValidMCPEnvironment(r.Launch.Environment, r.WorkerProfile().OCI.CredentialEnv)
}

func (r Recipe) validLaunch(executor string) bool {
	if r.Launch.Transport == "sse" {
		return validSSELaunch(r, executor)
	}
	if r.Launch.SSE != nil {
		return false
	}
	if command := r.Launch.File; command != nil {
		return validTrustedFileLaunch(r, command, executor)
	}
	if executor == "command" {
		return validSSH(r)
	}
	if r.Launch.SSH != nil {
		return false
	}
	if r.Launch.CLI != nil {
		return executor == "cli" && r.Source.Endpoint == "" && r.WorkerProfile().Validate() == nil
	}
	switch executor {
	case "mcp", "cli":
		return validImageLaunch(r)
	case "remote-mcp":
		return r.Source.Endpoint != ""
	default:
		return false
	}
}

func validSSELaunch(r Recipe, executor string) bool {
	return r.Launch.CLI == nil && r.Launch.SSH == nil && r.Launch.File == nil &&
		r.Launch.SSE != nil && r.Launch.SSE.Valid(r.Source.Endpoint) && executor == "remote-mcp"
}

func validTrustedFileLaunch(r Recipe, command *ev1.FileCommand, executor string) bool {
	return executor == "command" && r.Launch.Transport == "adapter:trusted-cli" && command.Valid() &&
		r.Launch.SSH == nil && r.Launch.CLI == nil && r.Source.Lock == command.Digest &&
		len(r.Inventory.Tools) == 1 && r.Inventory.Tools[command.Tool] == "connectors.manage"
}

func validSSH(r Recipe) bool {
	ssh := r.Launch.SSH
	return r.Launch.CLI == nil && ssh != nil && ssh.Valid() && r.Source.Endpoint == "ssh://"+ssh.Address() &&
		len(r.Inventory.Tools) == 1 && r.Inventory.Tools[ssh.Tool] == "ssh.exec"
}

func validImageLaunch(r Recipe) bool {
	if r.Source.Kind == "git" {
		return validGitLaunch(r)
	}
	if r.Source.Kind == "mcpb" {
		return wv1.BuiltPackage(r.Source.Image) && r.Source.Lock != "" && len(r.Launch.Argv) != 0 && r.Launch.WorkDir == wv1.BundleDir
	}
	return r.Source.Image != "" && len(r.Launch.Argv) != 0 && (r.Source.Kind != "package" || r.Source.Lock != "")
}

func validGitLaunch(r Recipe) bool {
	p := r.Source
	if p.Lock == "" || !wv1.ValidGitCommit(p.Commit) || !wv1.ValidGitProgram(r.Launch.Argv) {
		return false
	}
	if p.Build == nil {
		return wv1.BuiltPackage(p.Image)
	}
	return p.Build.Git != nil && p.Build.MCPB == nil && p.Build.Validate() == nil &&
		p.Build.URL == r.Source.URL && p.Build.Git.Commit == p.Commit && p.Build.Key() == p.Lock &&
		(p.Image == "" || wv1.BuiltPackage(p.Image))
}

func (r Recipe) compatibleAccess(executor string, access *ev1.ConnectorAccess) bool {
	if access.Destination.AccountOrigin && !OriginBound(r) {
		return false
	}
	if access.Destination.Kind == ev1.DestinationGit && r.Launch.CLI == nil {
		return false
	}
	env := ev1.WorkerEnvironment(access)
	if access.Destination.RemoteEndpoint == "" {
		return (executor == "mcp" || r.Launch.CLI != nil) && r.Source.Endpoint == "" && env != ""
	}
	return executor == "remote-mcp" && r.Source.Endpoint == access.Destination.RemoteEndpoint && env == ""
}

func (r Recipe) CompatibilityReason() string {
	if r.Compatible() {
		return ""
	}
	return "network access has no reviewed executor"
}

// validDescriptions bounds reviewed inventory text: descriptions may only
// accompany a declared tool and stay inside the per-tool review limit.
func validDescriptions(r Recipe) bool {
	if !slices.IsSorted(r.Inventory.ReadOnly) || len(slices.Compact(slices.Clone(r.Inventory.ReadOnly))) != len(r.Inventory.ReadOnly) {
		return false
	}
	for _, name := range r.Inventory.ReadOnly {
		if r.Inventory.Tools[name] == "" {
			return false
		}
	}
	total := 0
	for name, description := range r.Inventory.Descriptions {
		if r.Inventory.Tools[name] == "" || description == "" || len([]rune(description)) > 2048 {
			return false
		}
		total += len(description)
		if total > 4096 {
			return false
		}
	}
	return true
}
