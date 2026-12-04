package v1

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"golang.org/x/crypto/ssh"
)

const SSHPrivateKeyField = "private_key"
const SSHExecOp = "SSHExec"

type SSHCommand struct {
	Host    string              `json:"host"`
	Port    int                 `json:"port"`
	User    string              `json:"user"`
	HostKey string              `json:"host_key"`
	Tool    string              `json:"tool"`
	Launch  wv1.CommandTemplate `json:"launch"`
	Probe   json.RawMessage     `json:"probe"`
}

var (
	hostname = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,252}$`)
	sshUser  = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	sshTool  = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,47}$`)
)

func (c SSHCommand) Address() string { return net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) }

func (c SSHCommand) PinnedHostKey() (ssh.PublicKey, []string, error) {
	if len(c.HostKey) > 4096 {
		return nil, nil, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(c.HostKey))
	if err != nil || strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) != c.HostKey {
		return nil, nil, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	switch key.Type() {
	case ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521:
		return key, []string{key.Type()}, nil
	case ssh.KeyAlgoRSA:
		return key, []string{ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSASHA512}, nil
	default:
		return nil, nil, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
}

func (c SSHCommand) Valid() bool {
	_, _, err := c.PinnedHostKey()
	if err != nil || !hostname.MatchString(c.Host) || !sshUser.MatchString(c.User) ||
		c.Port <= 0 || c.Port > 65535 || !sshTool.MatchString(c.Tool) || c.Launch.Validate() != nil {
		return false
	}
	_, err = c.ProbeArgv()
	return err == nil
}

func (c SSHCommand) ProbeArgv() ([]string, error) {
	if _, err := canonicalCommandProbe(c.Probe); err != nil {
		return nil, err
	}
	argv, err := c.Launch.Bind(c.Probe)
	if err != nil {
		return nil, fmt.Errorf("bind reviewed SSH verification: %w", err)
	}
	return argv, nil
}

func (c SSHCommand) MarshalJSON() ([]byte, error) {
	type wire SSHCommand
	var err error
	c.Probe, err = canonicalCommandProbe(c.Probe)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(wire(c))
	if err != nil {
		return nil, fmt.Errorf("encode SSH command: %w", err)
	}
	return raw, nil
}

func (c SSHCommand) CredentialAccess() ConnectorAccess {
	return ConnectorAccess{ConnectorDestination: ConnectorDestination{Kind: DestinationSSH, SSH: &c},
		ConnectorApplication: ConnectorApplication{SSHKey: SSHPrivateKeyField}, Verification: &ConnectorVerification{ExitZero: true}}
}

func (c SSHCommand) Scope() string {
	raw, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("ssh:%x", sha256.Sum256(raw))
}

type SSHRequest struct {
	Command       SSHCommand
	Binding       cv1.ConnectorBinding
	Arguments     json.RawMessage `json:",omitempty"`
	Verify        bool            `json:",omitempty"`
	DispatchProof string          `json:"dispatch_proof,omitempty"`
}

func (r SSHRequest) ReviewedArgv() ([]string, error) {
	if !r.Command.Valid() {
		return nil, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	if !r.Command.CredentialAccess().Binds(r.Binding) {
		return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	if r.Verify {
		if len(r.Arguments) != 0 {
			return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		return r.Command.ProbeArgv()
	}
	argv, err := r.Command.Launch.Bind(r.Arguments)
	if err != nil {
		return nil, fmt.Errorf("bind SSH arguments: %w", err)
	}
	return argv, nil
}

func (r SSHRequest) VerifyDispatch(key ed25519.PublicKey, now time.Time, call string) error {
	proof := r.DispatchProof
	r.DispatchProof = ""
	return verifyDispatch(key, now, proof, dispatchFrame{SSHExecOp, call, r})
}

type SSHResult struct {
	Stdout       string               `json:"stdout"`
	Stderr       string               `json:"stderr"`
	ExitCode     int                  `json:"exit_code"`
	Verification cv1.ConnectorOutcome `json:",omitempty"`
}

func (c Client) SSHExec(ctx context.Context, r SSHRequest, key string) (SSHResult, error) {
	var out SSHResult
	r.DispatchProof = ""
	proof, err := c.Dispatch.sign(dispatchFrame{SSHExecOp, key, r})
	if err != nil {
		return out, err
	}
	r.DispatchProof = proof
	err = c.call(ctx, "SSHExec", r, &out, key)
	return out, err
}
