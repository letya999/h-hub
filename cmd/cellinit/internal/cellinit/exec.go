//go:build linux

// Package cellinit runs one bounded command in the worker's PID namespace.
package cellinit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const grace = 250 * time.Millisecond

// ErrUnclean tells the caller to shut down the isolated cell.
var ErrUnclean = errors.New("worker process tree did not exit")

// Run executes one command without inheriting cellinit's environment.
// The caller serializes calls and shuts down the cell on ErrUnclean.
func Run(ctx context.Context, req wv1.ExecReq) (_ wv1.ExecResp, retErr error) {
	if err := validateAndResolveCommand(&req); err != nil {
		return wv1.ExecResp{}, err
	}
	dir, err := openWorkdir(req.Workdir)
	if err != nil {
		return wv1.ExecResp{}, herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err).With("slot", "workdir") //nolint:wrapcheck // shared error form
	}
	defer dir.Close() //nolint:errcheck // best-effort close
	ctx, cancel := context.WithTimeout(ctx, time.Duration(req.TimeoutMS)*time.Millisecond)
	defer cancel()
	var stdout, stderr stream
	cmd := skillCommand(ctx, req, dir)
	defer func() { retErr = errors.Join(retErr, closeSkillDescriptors(cmd)) }()
	if err := setCommandStreams(cmd, req.Credentials, &stdout, &stderr); err != nil {
		return wv1.ExecResp{}, err
	}
	cmd.Cancel, cmd.WaitDelay = killChildren, grace
	if err := cmd.Start(); err != nil {
		return wv1.ExecResp{}, herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err).With("slot", "argv") //nolint:wrapcheck // shared error form
	}
	if err := finishCommand(ctx, cmd); err != nil {
		return wv1.ExecResp{}, err
	}
	return commandOutput(ctx, cmd, stdout, stderr), nil
}

func commandOutput(ctx context.Context, cmd *exec.Cmd, stdout, stderr stream) wv1.ExecResp {
	return wv1.ExecResp{ExitCode: cmd.ProcessState.ExitCode(), Stdout: string(stdout.buf), Stderr: string(stderr.buf),
		Truncated: stdout.truncated || stderr.truncated, TimedOut: errors.Is(ctx.Err(), context.DeadlineExceeded)}
}

func finishCommand(ctx context.Context, cmd *exec.Cmd) error {
	err := waitCommand(ctx, cmd)
	if errors.Is(err, ErrUnclean) {
		return err
	}
	if reapErr := reapChildren(); reapErr != nil {
		return fmt.Errorf("%w: %w", ErrUnclean, reapErr)
	}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) && !errors.Is(err, exec.ErrWaitDelay) {
		return fmt.Errorf("wait worker command: %w", err)
	}
	return nil
}

func skillCommand(ctx context.Context, req wv1.ExecReq, dir *os.File) *exec.Cmd {
	cmd := hardenedCommand(ctx, req.Argv, len(req.Credentials.Fields))
	cmd.Dir = fmt.Sprintf("/proc/self/fd/%d", dir.Fd())
	cmd.Env = environment(req.Env)
	cmd.Stdin = strings.NewReader(req.Stdin)
	return cmd
}

func openWorkdir(rel string) (*os.File, error) {
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, fmt.Errorf("open workspace: %w", err)
	}
	defer root.Close() //nolint:errcheck // best-effort close
	dir, err := root.Open(path.Clean(rel))
	if err != nil {
		return nil, fmt.Errorf("open working directory: %w", err)
	}
	if fi, err := dir.Stat(); err != nil || !fi.IsDir() {
		return nil, errors.Join(err, dir.Close(), errors.New("worker directory required"))
	}
	return dir, nil
}

func environment(extra map[string]string) []string {
	env := []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/tmp", "TMPDIR=/tmp", "LANG=C.UTF-8"}
	for key, value := range extra {
		env = append(env, key+"="+value)
	}
	slices.Sort(env)
	return env
}

func waitCommand(ctx context.Context, cmd *exec.Cmd) error {
	result := make(chan error, 1)
	go func() { result <- cmd.Wait() }()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
	}
	timer := time.NewTimer(3 * grace)
	defer timer.Stop()
	select {
	case err := <-result:
		return err
	case <-timer.C:
		return ErrUnclean
	}
}

func killChildren() error {
	if err := syscall.Kill(-1, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("kill worker children: %w", err)
	}
	return nil
}

func reapChildren() error {
	if err := killChildren(); err != nil {
		return err
	}
	deadline := time.NewTimer(grace)
	defer deadline.Stop()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		pid, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil)
		if errors.Is(err, syscall.ECHILD) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reap worker children: %w", err)
		}
		if pid > 0 {
			continue
		}
		select {
		case <-deadline.C:
			return ErrUnclean
		case <-tick.C:
		}
	}
}

func resolveSkillCommand(req *wv1.ExecReq) error {
	skill := req.Skill
	rel := path.Join("skills", skill.Name)
	base := path.Join(workspace, rel)
	revision, err := os.ReadFile(path.Join(base, ".hhub-revision"))
	if err != nil || string(revision) != skill.Revision {
		return herrors.ErrStale
	}
	req.Argv = append([]string{skill.Interpreter(), path.Join(base, skill.Script)}, req.Argv...)
	req.Workdir = rel
	return nil
}

func setCommandStreams(cmd *exec.Cmd, credentials wv1.SkillCredentials, stdout, stderr *stream) error {
	if len(credentials.Fields) == 0 {
		cmd.Stdout, cmd.Stderr = stdout, stderr
		return nil
	}
	return passSkillCredentials(cmd, credentials, credentialDirectory)
}

func validateAndResolveCommand(command *wv1.ExecReq) error {
	if os.Getpid() != 1 {
		return errors.New("cellinit must be PID 1")
	}
	if err := command.Validate(); err != nil {
		return fmt.Errorf("validate worker command: %w", err)
	}
	if command.Skill != nil {
		if err := resolveSkillCommand(command); err != nil {
			return err
		}
	}
	return nil
}
