package v1

import (
	"context"
	"regexp"
)

const (
	CLITransportOp = "CLITransport"
	SSHExecOp      = "SSHExec"
)

type Command struct {
	Operation string `json:"operation"`
	Provider  string `json:"provider,omitempty"`
	Repo      string `json:"repo,omitempty"`
	Host      string `json:"host,omitempty"`
	User      string `json:"user,omitempty"`
	HostKey   string `json:"host_key,omitempty"`
}

var (
	repository = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}(/[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}){1,4}$`)
	hostname   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,252}$`)
	sshUser    = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	hostKey    = regexp.MustCompile(`^ssh-ed25519 [a-zA-Z0-9+/]{68}=?$`)
)

func (c Command) GitHost() string {
	switch c.Provider {
	case "github":
		return "github.com"
	case "gitlab":
		return "gitlab.com"
	default:
		return ""
	}
}

func (c Command) ValidCLI() bool {
	return c.Operation == CLITransportOp && c.GitHost() != "" && repository.MatchString(c.Repo) &&
		c.Host == "" && c.User == "" && c.HostKey == ""
}

func (c Command) ValidSSH() bool {
	return c.Operation == SSHExecOp && c.Provider == "" && c.Repo == "" && hostname.MatchString(c.Host) &&
		sshUser.MatchString(c.User) && hostKey.MatchString(c.HostKey)
}

type CommandResult struct {
	Output string `json:"output"`
}

func (c Client) CLITransport(ctx context.Context, req Command, key string) (CommandResult, error) {
	var out CommandResult
	err := c.call(ctx, "CLITransport", req, &out, key)
	return out, err
}

func (c Client) SSHExec(ctx context.Context, req Command, key string) (CommandResult, error) {
	var out CommandResult
	err := c.call(ctx, "SSHExec", req, &out, key)
	return out, err
}

func (c Client) RunCommand(ctx context.Context, req Command, key string) (CommandResult, error) {
	if req.Operation == SSHExecOp {
		return c.SSHExec(ctx, req, key)
	}
	return c.CLITransport(ctx, req, key)
}
