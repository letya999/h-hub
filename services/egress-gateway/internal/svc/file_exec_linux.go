package svc

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/proctree"
)

const credentialFileRoot = "/dev/shm/hhub-credential-files"
const linuxTmpfsMagic = 0x01021994

// PrepareCredentialFiles removes leftovers in this service's private tmpfs.
func PrepareCredentialFiles() error {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(filepath.Dir(credentialFileRoot), &fs); err != nil || fs.Type != linuxTmpfsMagic {
		return fmt.Errorf("credential file directory requires a private tmpfs")
	}
	root, err := os.OpenRoot(filepath.Dir(credentialFileRoot))
	if err != nil {
		return fmt.Errorf("open credential tmpfs: %w", err)
	}
	name := filepath.Base(credentialFileRoot)
	if err := root.RemoveAll(name); err != nil {
		return errors.Join(fmt.Errorf("clean credential tmpfs: %w", err), root.Close())
	}
	return errors.Join(root.Mkdir(name, 0o700), root.Close())
}

func (c Credentials) fileExec(ctx context.Context, r ev1.FileExecReq) (ev1.SSHResult, error) {
	argv, err := r.ReviewedArgv()
	if err != nil {
		return ev1.SSHResult{}, fmt.Errorf("review trusted CLI: %w", err)
	}
	bin, err := openTrustedExecutor(r.Command)
	if err != nil {
		return ev1.SSHResult{}, err
	}
	defer bin.Close() //nolint:errcheck // read-only pinned executable
	if r.Preflight {
		return ev1.SSHResult{}, nil
	}
	lease := cv1.AcquireConnectorReq{Binding: r.Binding, Verify: r.Verify, Destination: r.Command.Recipient(), Operation: r.Command.Tool}
	return withConnectorLease(ctx, c, lease, func(fields map[string]string) (ev1.SSHResult, error) {
		out, err := runFileExecutor(ctx, r.Command, bin, argv, fields)
		return commandVerification(out, err, r.Verify)
	})
}

func openTrustedExecutor(command ev1.FileCommand) (*os.File, error) {
	root, err := os.OpenRoot(ev1.TrustedExecutorDir)
	if err != nil {
		return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	bin, err := root.Open(command.Executor)
	closeErr := root.Close()
	if err := errors.Join(err, closeErr); err != nil {
		if bin != nil {
			err = errors.Join(err, bin.Close())
		}
		return nil, fmt.Errorf("read installed executor: %w", err)
	}
	if !pinnedExecutor(bin, command.Digest) {
		return nil, errors.Join(herrors.New(herrors.CodeForbidden, "err.tool-denied"), bin.Close())
	}
	return bin, nil
}

func pinnedExecutor(file *os.File, expected string) bool {
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 || info.Size() > 64<<20 {
		return false
	}
	digest := sha256.New()
	_, err = io.Copy(digest, file)
	return err == nil && fmt.Sprintf("sha256:%x", digest.Sum(nil)) == expected
}

func runFileExecutor(ctx context.Context, recipe ev1.FileCommand, bin *os.File, argv []string,
	fields map[string]string) (_ ev1.SSHResult, retErr error) {
	raw, err := fileCredential(recipe, fields)
	if err != nil {
		return ev1.SSHResult{}, err
	}
	defer clear(raw)
	dir, err := os.MkdirTemp(credentialFileRoot, "call-")
	if err != nil {
		return ev1.SSHResult{}, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			retErr = errors.Join(retErr, herrors.New(herrors.CodeUnavailable, "err.unavailable"))
		}
	}()
	path := filepath.Join(dir, recipe.Path)
	if err := writeScopedFile(path, raw); err != nil {
		return ev1.SSHResult{}, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	result, err := executeFileCommand(ctx, recipe, bin, append(argv[1:], recipe.FileFlag, path))
	if err != nil {
		return result, err
	}
	if exposesFileCredential(result, raw, fields) {
		return ev1.SSHResult{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return result, nil
}

func fileCredential(recipe ev1.FileCommand, fields map[string]string) ([]byte, error) {
	selected := make(map[string]string)
	for _, name := range cv1.ConnectorFields(recipe.Fields) {
		if fields[name] == "" {
			return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
		}
		selected[name] = fields[name]
	}
	if recipe.Format == "bytes" {
		bytes, err := base64.StdEncoding.Strict().DecodeString(selected[recipe.Fields])
		if err != nil {
			return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
		}
		return bytes, nil
	}
	return json.Marshal(selected) //nolint:wrapcheck // a bounded map of strings has no marshal failure
}

func writeScopedFile(path string, raw []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("make credential directory: %w", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return fmt.Errorf("create credential file: %w", err)
	}
	_, err = file.Write(raw)
	return errors.Join(err, file.Close())
}

func executeFileCommand(ctx context.Context, recipe ev1.FileCommand, bin *os.File, args []string) (ev1.SSHResult, error) {
	timeout, cancel := context.WithTimeout(ctx, time.Duration(recipe.Launch.TimeoutMillis)*time.Millisecond)
	defer cancel()
	stdout := commandBuffer{limit: recipe.Launch.OutputBytes}
	stderr := commandBuffer{limit: recipe.Launch.OutputBytes}
	cmd := exec.CommandContext(timeout, "/proc/self/fd/3", args...)
	cmd.Args[0] = recipe.Executor
	cmd.ExtraFiles = []*os.File{bin}
	cmd.Env = []string{}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.SysProcAttr = proctree.GroupedSysProcAttr()
	cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL
	cmd.Cancel = func() error { return proctree.KillGroup(cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	return fileCommandResult(cmd, &stdout, &stderr, errors.Join(timeout.Err(), err))
}

func fileCommandResult(cmd *exec.Cmd, stdout, stderr *commandBuffer, err error) (ev1.SSHResult, error) {
	var exit *exec.ExitError
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
		stdout.overflow || stderr.overflow || err != nil && !errors.As(err, &exit) {
		return ev1.SSHResult{}, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	return ev1.SSHResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: cmd.ProcessState.ExitCode()}, nil
}

func exposesFileCredential(result ev1.SSHResult, raw []byte, fields map[string]string) bool {
	data := []byte(result.Stdout + "\n" + result.Stderr)
	if reflectsCredential(data, string(raw)) {
		return true
	}
	for _, field := range fields {
		if reflectsCredential(data, field) {
			return true
		}
	}
	return false
}
