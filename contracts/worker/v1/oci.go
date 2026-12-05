package v1

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
)

// OCI is the operator-reviewed command in a digest-pinned image.
// Its arguments never come from an MCP client.
type OCI struct {
	Inventory   string            `yaml:"inventory,omitempty" json:"inventory,omitempty"`
	Tools       map[string]string `yaml:"tools" json:"tools"`
	Credential  string            `yaml:"credential,omitempty" json:"credential,omitempty"`
	Executor    string            `yaml:"executor" json:"executor"`
	Environment []string          `yaml:"environment,omitempty" json:"environment,omitempty"`
	Argv        []string          `yaml:"argv" json:"argv"`
	WorkDir     string            `yaml:"work_dir,omitempty" json:"work_dir,omitempty"`
	Probe       bool              `yaml:"probe,omitempty" json:"probe,omitempty"`
	PeerEnv     string            `yaml:"peer_env,omitempty" json:"peer_env,omitempty"`
	PeerURLEnv  string            `yaml:"peer_url_env,omitempty" json:"peer_url_env,omitempty"`
	PeerFileEnv string            `yaml:"peer_file_env,omitempty" json:"peer_file_env,omitempty"`
	PeerJSONKey string            `yaml:"peer_json_key,omitempty" json:"peer_json_key,omitempty"`
	Command     *CommandTemplate  `yaml:"command,omitempty" json:"command,omitempty"`
	// ProxyLease is the signed egress capability minted by tool-hub at launch.
	// The controller places it in the worker's proxy variables; the recipe
	// itself never carries one.
	ProxyLease string `yaml:"proxy_lease,omitempty" json:"proxy_lease,omitempty"`
}

type MCPProgram struct {
	Argv, Environment []string
	Peer              PeerBinding
}

func (p MCPProgram) Valid() bool {
	return fixedProgram(p.Argv) && p.Peer.Valid() && ValidMCPEnvironment(p.Environment, p.Peer)
}

func ValidMCPEnvironment(names []string, peer PeerBinding) bool {
	if len(names) > 16 {
		return false
	}
	previous := ""
	for _, name := range names {
		if name <= previous || !allowedMCPEnvName(name, peer) {
			return false
		}
		previous = name
	}
	return true
}

// MCPEnvironment selects only reviewed names from the pinned image or worker environment.
func MCPEnvironment(names, entries []string) ([]string, error) {
	values := make(map[string]string, len(entries))
	for _, entry := range entries {
		if name, value, ok := strings.Cut(entry, "="); ok {
			values[name] = value
		}
	}
	selected := make([]string, 0, len(names))
	for _, name := range names {
		value, ok := values[name]
		if !ok || len(value) > 8192 {
			return nil, fmt.Errorf("reviewed STDIO environment variable %s is missing or too large", name)
		}
		selected = append(selected, name+"="+value)
	}
	return selected, nil
}

func allowedMCPEnvName(name string, peer PeerBinding) bool {
	if !ValidPeerEnv(name) || strings.HasPrefix(name, "HHUB_") || name == "PATH" || name == "HOME" || name == "TMPDIR" {
		return false
	}
	return name != peer.URL && name != peer.FileEnv && !slices.Contains(peer.Credentials(), name)
}

func (r OCI) validEnvironment() bool {
	return len(r.Environment) == 0 || r.Executor == "mcp" && ValidMCPEnvironment(r.Environment, r.PeerBinding())
}

var toolName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)
var digestHex = regexp.MustCompile(`^[0-9a-f]{64}$`)
var ociPin = regexp.MustCompile(`^[a-z0-9]+([.-][a-z0-9]+)*(:[0-9]+)?(/[a-z0-9]+([._-]+[a-z0-9]+)*)+@sha256:[0-9a-f]{64}$`)

func (r OCI) valid(image string) bool {
	return ociPin.MatchString(image) && r.validTools() && r.validCommand() && r.validPeer() && r.validEnvironment() &&
		ValidOCIWorkDir(r.WorkDir) && validProxyLease(r.ProxyLease)
}

// validProxyLease bounds the minted lease the controller copies into the
// worker environment. Verification is the proxy's task; the contract only
// keeps the value environment-safe.
func validProxyLease(lease string) bool {
	return lease == "" || len(lease) <= 8192 && !strings.ContainsAny(lease, "\x00\r\n\t ")
}

func (r OCI) validPeer() bool {
	peer := r.PeerBinding()
	return peer == (PeerBinding{}) || (r.Executor == "mcp" || r.Command != nil) && peer.Valid()
}

func (r OCI) PeerBinding() PeerBinding {
	return PeerBinding{Credential: r.PeerEnv, URL: r.PeerURLEnv, FileEnv: r.PeerFileEnv, JSONKey: r.PeerJSONKey}
}

func (r OCI) validTools() bool {
	if len(r.Tools) == 0 {
		return r.Probe && r.Executor == "mcp"
	}
	for name, capability := range r.Tools {
		if !toolName.MatchString(name) || capability == "" {
			return false
		}
	}
	return true
}

func (r OCI) validCommand() bool {
	if r.Command != nil {
		return r.validReviewedCLI()
	}
	switch r.Executor {
	case "mcp":
		return r.Credential == "" && validMCPInventory(r.Inventory, r.Probe) && fixedProgram(r.Argv)
	case "cli":
		return len(r.Tools) == 1 && r.Inventory == "" && cv1.CLIRef(r.Credential) && fixedProgram(r.Argv)
	default:
		return false
	}
}

func validMCPInventory(digest string, probe bool) bool {
	if probe {
		return digest == ""
	}
	return digestHex.MatchString(digest)
}

func (r OCI) validReviewedCLI() bool {
	return r.Executor == "cli" && len(r.Tools) == 1 && len(r.Argv) == 0 && r.Inventory == "" &&
		r.Credential == "" && !r.Probe && r.Command.Validate() == nil
}

// ValidOCIWorkDir accepts a fixed directory inside the reviewed image.
func ValidOCIWorkDir(dir string) bool {
	return dir == "" || path.IsAbs(dir) && path.Clean(dir) == dir && !strings.ContainsAny(dir, "\x00\r\n")
}

func fixedProgram(argv []string) bool {
	return len(argv) > 0 && path.IsAbs(argv[0]) && path.Clean(argv[0]) == argv[0] && validArgs(argv)
}
