package v1

import (
	"path"
	"regexp"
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
	Argv        []string          `yaml:"argv" json:"argv"`
	WorkDir     string            `yaml:"work_dir,omitempty" json:"work_dir,omitempty"`
	Probe       bool              `yaml:"probe,omitempty" json:"probe,omitempty"`
	PeerEnv     string            `yaml:"peer_env,omitempty" json:"peer_env,omitempty"`
	PeerURLEnv  string            `yaml:"peer_url_env,omitempty" json:"peer_url_env,omitempty"`
	PeerFileEnv string            `yaml:"peer_file_env,omitempty" json:"peer_file_env,omitempty"`
	PeerJSONKey string            `yaml:"peer_json_key,omitempty" json:"peer_json_key,omitempty"`
}

var toolName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)
var digestHex = regexp.MustCompile(`^[0-9a-f]{64}$`)
var ociPin = regexp.MustCompile(`^[a-z0-9]+([.-][a-z0-9]+)*(:[0-9]+)?(/[a-z0-9]+([._-]+[a-z0-9]+)*)+@sha256:[0-9a-f]{64}$`)

func (r OCI) valid(image string) bool {
	return ociPin.MatchString(image) && r.validTools() && r.validCommand() && r.validPeer() && ValidOCIWorkDir(r.WorkDir)
}

func (r OCI) validPeer() bool {
	return r.PeerEnv+r.PeerURLEnv+r.PeerFileEnv+r.PeerJSONKey == "" || r.Executor == "mcp" &&
		(PeerBinding{Credential: r.PeerEnv, URL: r.PeerURLEnv, FileEnv: r.PeerFileEnv, JSONKey: r.PeerJSONKey}).Valid()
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
	switch r.Executor {
	case "mcp":
		if r.Credential != "" || (r.Probe && r.Inventory != "") || (!r.Probe && !digestHex.MatchString(r.Inventory)) {
			return false
		}
	case "cli":
		if len(r.Tools) != 1 || r.Inventory != "" || !cv1.CLIRef(r.Credential) {
			return false
		}
	default:
		return false
	}
	return fixedProgram(r.Argv)
}

// ValidOCIWorkDir accepts a fixed directory inside the reviewed image.
func ValidOCIWorkDir(dir string) bool {
	return dir == "" || path.IsAbs(dir) && path.Clean(dir) == dir && !strings.ContainsAny(dir, "\x00\r\n")
}

func fixedProgram(argv []string) bool {
	return len(argv) > 0 && path.IsAbs(argv[0]) && path.Clean(argv[0]) == argv[0] && validArgs(argv)
}
