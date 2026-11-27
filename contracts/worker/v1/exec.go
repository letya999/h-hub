// Package v1 is the direct HTTP contract for an isolated cell.
package v1

import (
	"encoding/json"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"time"

	herrors "github.com/letya999/h-hub/shared/errors"
)

const (
	ExecPath    = "/exec"
	WritePath   = "/write"
	ReadPath    = "/read"
	ClosePath   = "/close"
	ListPath    = "/list"
	HealthPath  = "/healthz"
	Loopback    = "127.0.0.1:9000"
	MaxBody     = 128 << 10
	MaxOutput   = 32 << 10
	MaxDuration = 1800 * time.Second
	MaxYield    = 60 * time.Second
)

type SkillCredentials struct {
	Scope     SkillRun          `json:"scope"`
	Call      string            `json:"call"`
	ExpiresAt int64             `json:"expires_at"`
	Fields    map[string]string `json:"fields"`
}

type ExecReq struct {
	Argv        []string          `json:"argv,omitempty"`
	Command     string            `json:"command,omitempty"`
	Workdir     string            `json:"workdir,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Stdin       string            `json:"stdin,omitempty"`
	TimeoutMS   int               `json:"timeout_ms"`
	YieldMS     int               `json:"yield_ms,omitempty"`
	Pty         bool              `json:"pty,omitempty"`
	Cols        int               `json:"cols,omitempty"`
	Rows        int               `json:"rows,omitempty"`
	Skill       *SkillRun         `json:"skill,omitempty"`
	Credentials SkillCredentials  `json:"-"`
}

type ExecResp struct {
	Status    string `json:"status"` // "exited" or "running"
	Session   string `json:"session,omitempty"`
	ExitCode  int    `json:"exit_code"`
	Stdout    string `json:"stdout,omitempty"`
	Stderr    string `json:"stderr,omitempty"`
	Output    string `json:"output,omitempty"`
	Cursor    uint64 `json:"cursor"`
	Dropped   uint64 `json:"dropped_bytes"`
	Truncated bool   `json:"truncated"`
	TimedOut  bool   `json:"timed_out"`
}

// Decode reads exactly one command with declared slots.
func Decode(in io.Reader) (ExecReq, error) {
	var r ExecReq
	dec := json.NewDecoder(in)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return r, herrors.Wrap(herrors.CodeInvalid, "err.decode", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return r, herrors.New(herrors.CodeInvalid, "err.decode")
	}
	if err := r.Validate(); err != nil {
		return r, fmt.Errorf("worker arguments: %w", err)
	}
	return r, nil
}

var varName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

func (r ExecReq) Validate() error {
	if err := r.validateCommand(); err != nil {
		return err
	}
	if err := r.validateTiming(); err != nil {
		return err
	}
	if len(r.Stdin) > 32<<10 {
		return invalidSlot("stdin")
	}
	if !validWorkdir(r.Workdir) {
		return invalidSlot("workdir")
	}
	if !validEnv(r.Env) {
		return invalidSlot("env")
	}
	if r.Cols < 0 || r.Cols > 512 || r.Rows < 0 || r.Rows > 512 {
		return invalidSlot("cols")
	}
	return nil
}

func (r ExecReq) validateTiming() error {
	if r.TimeoutMS < 0 || r.TimeoutMS > int(MaxDuration/time.Millisecond) {
		return invalidSlot("timeout_ms")
	}
	if r.TimeoutMS == 0 && !r.Pty {
		return invalidSlot("timeout_ms")
	}
	if r.YieldMS < 0 || r.YieldMS > int(MaxYield/time.Millisecond) {
		return invalidSlot("yield_ms")
	}
	return nil
}

func invalidSlot(slot string) error {
	return herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("slot", slot) //nolint:wrapcheck // shared error form
}

func validArgs(args []string) bool {
	if len(args) > 64 {
		return false
	}
	size := 0
	for _, a := range args {
		size += len(a)
		if size > 16<<10 || strings.ContainsRune(a, 0) {
			return false
		}
	}
	return true
}

func validWorkdir(dir string) bool {
	if len(dir) > 512 || strings.ContainsAny(dir, "\\\x00") || path.IsAbs(dir) {
		return false
	}
	for _, name := range strings.Split(dir, "/") {
		if name == ".." {
			return false
		}
	}
	return true
}

func validEnv(env map[string]string) bool {
	if len(env) > 32 {
		return false
	}
	for key, value := range env {
		if !varName.MatchString(key) || reservedEnv(key) || len(value) > 4096 || strings.ContainsRune(value, 0) {
			return false
		}
	}
	return true
}

func reservedEnv(key string) bool {
	key = strings.ToUpper(key)
	switch key {
	case "PATH", "HOME", "TMPDIR", "ENV", "BASH_ENV", "SSH_AUTH_SOCK", "KUBECONFIG", "DATABASE_URL",
		"LD_PRELOAD", "LD_LIBRARY_PATH", "DYLD_INSERT_LIBRARIES", "NODE_OPTIONS", "PYTHONINSPECT":
		return true
	}
	for _, prefix := range []string{"HHUB_", "DOCKER_", "POSTGRES_", "DYLD_"} {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

func (r ExecReq) validateCommand() error {
	if r.Skill != nil {
		return r.validateSkillCommand()
	}
	if r.Command != "" && len(r.Argv) != 0 {
		return invalidSlot("command")
	}
	if r.Command != "" {
		if len(r.Command) > 16<<10 || strings.ContainsRune(r.Command, 0) {
			return invalidSlot("command")
		}
		return nil
	}
	if len(r.Argv) == 0 || r.Argv[0] == "" || !validArgs(r.Argv) {
		return invalidSlot("argv")
	}
	return nil
}

func (r ExecReq) validateSkillCommand() error {
	if err := r.Skill.Validate(); err != nil {
		return err
	}
	if r.Command != "" || r.Pty || len(r.Env) != 0 || (r.Workdir != "" && r.Workdir != ".") {
		return invalidSlot("skill")
	}
	if !validArgs(append([]string{r.Skill.Interpreter()}, r.Argv...)) {
		return invalidSlot("argv")
	}
	return nil
}

// ShellArgv renders the final argument vector for the process to exec.
func (r ExecReq) ShellArgv() []string {
	if r.Command != "" {
		return []string{"/bin/bash", "-c", r.Command}
	}
	return r.Argv
}
