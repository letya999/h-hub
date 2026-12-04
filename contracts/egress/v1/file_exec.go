package v1

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const FileExecOp = "FileExec"
const TrustedExecutorDir = "/usr/local/libexec/hhub"

var executorDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

type FileCommand struct {
	Executor string              `json:"executor"`
	Digest   string              `json:"digest"`
	Tool     string              `json:"tool"`
	Path     string              `json:"path"`
	Format   string              `json:"format"`
	Fields   string              `json:"fields"`
	FileFlag string              `json:"file_flag"`
	Launch   wv1.CommandTemplate `json:"launch"`
	Probe    json.RawMessage     `json:"probe"`
}

func (c FileCommand) Valid() bool {
	if !sshTool.MatchString(c.Executor) || !sshTool.MatchString(c.Tool) || !executorDigest.MatchString(c.Digest) {
		return false
	}
	if !validCredentialFileTarget(c) {
		return false
	}
	fields := cv1.ConnectorFields(c.Fields)
	if c.Fields == "" || len(fields) == 0 || c.Format != "json" && (c.Format != "bytes" || len(fields) != 1) {
		return false
	}
	if c.Launch.Validate() != nil || c.Launch.Argv[0] != TrustedExecutorDir+"/"+c.Executor {
		return false
	}
	_, err := c.Launch.Bind(c.Probe)
	return err == nil
}

func validCredentialFileTarget(c FileCommand) bool {
	flag, ok := strings.CutPrefix(c.FileFlag, "--")
	return ok && sshTool.MatchString(flag) && len(c.Path) <= 240 && c.Path != "." &&
		fs.ValidPath(c.Path) && !strings.ContainsAny(c.Path, "\\\x00\r\n")
}

func (c FileCommand) Recipient() string { return "file-cli:" + c.Executor }

func (c FileCommand) CredentialAccess() ConnectorAccess {
	return ConnectorAccess{ConnectorDestination: ConnectorDestination{Kind: DestinationCLI, CLI: &c},
		ConnectorApplication: ConnectorApplication{FileFields: c.Fields}, Verification: &ConnectorVerification{ExitZero: true}}
}

func (c FileCommand) Scope() string {
	raw, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("file-cli:%x", sha256.Sum256(raw))
}

// MarshalJSON makes the probe stable across JSONB round trips.
func (c FileCommand) MarshalJSON() ([]byte, error) {
	type wire FileCommand
	var err error
	c.Probe, err = canonicalCommandProbe(c.Probe)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(wire(c))
	if err != nil {
		return nil, fmt.Errorf("encode trusted command: %w", err)
	}
	return raw, nil
}

func canonicalCommandProbe(raw json.RawMessage) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var probe map[string]any
	if !json.Valid(raw) || decoder.Decode(&probe) != nil || probe == nil {
		return nil, fmt.Errorf("invalid command probe")
	}
	canonical, err := json.Marshal(probe)
	if err != nil {
		return nil, fmt.Errorf("encode command probe: %w", err)
	}
	return canonical, nil
}

type FileExecReq struct {
	Command           FileCommand
	Binding           cv1.ConnectorBinding
	Arguments         json.RawMessage `json:",omitempty"`
	Verify, Preflight bool
	DispatchProof     string `json:"dispatch_proof,omitempty"`
}

func (r FileExecReq) ReviewedArgv() ([]string, error) {
	if !r.Command.CredentialAccess().Binds(r.Binding) ||
		r.Preflight && r.Verify {
		return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	if r.Verify || r.Preflight {
		if len(r.Arguments) != 0 {
			return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		r.Arguments = r.Command.Probe
	}
	argv, err := r.Command.Launch.Bind(r.Arguments)
	if err != nil {
		return nil, fmt.Errorf("bind trusted command arguments: %w", err)
	}
	if substitutesOption(argv, r.Command.Launch.Argv) {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return argv, nil
}

func substitutesOption(argv, template []string) bool {
	for i, arg := range argv {
		if arg != template[i] && strings.HasPrefix(arg, "-") {
			return true
		}
	}
	return false
}

func (r FileExecReq) VerifyDispatch(key ed25519.PublicKey, now time.Time, call string) error {
	proof := r.DispatchProof
	r.DispatchProof = ""
	return verifyDispatch(key, now, proof, dispatchFrame{FileExecOp, call, r})
}

func (c Client) FileExec(ctx context.Context, r FileExecReq, key string) (SSHResult, error) {
	var out SSHResult
	r.DispatchProof = ""
	proof, err := c.Dispatch.sign(dispatchFrame{FileExecOp, key, r})
	if err != nil {
		return out, err
	}
	r.DispatchProof = proof
	err = c.call(ctx, "FileExec", r, &out, key)
	return out, err
}
