//go:build linux

package cellinit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

const cliStage = credentialDirectory + "/cli-credential"

func InstallCLI(input io.Reader) error {
	raw, err := io.ReadAll(io.LimitReader(input, wv1.MaxBody+1))
	var lease wv1.CLICredential
	if err != nil || len(raw) > wv1.MaxBody || json.Unmarshal(raw, &lease) != nil || lease.Call == "" || lease.Value == "" {
		return errors.New("invalid CLI credential delivery")
	}
	return stageEnvelope(raw, cliStage)
}

// CLIHandler exposes the approved command only. Each CLI generation accepts one call.
func CLIHandler(token string, argv []string) (http.Handler, error) {
	if len(token) < 32 || len(argv) == 0 {
		return nil, errors.New("missing CLI generation or command")
	}
	var claim sync.Mutex
	mux := http.NewServeMux()
	mux.Handle("GET "+wv1.HealthPath, httpapi.Handle(token, health))
	mux.Handle("POST "+wv1.ExecPath, httpapi.Handle(token, func(w http.ResponseWriter, r *http.Request) error {
		var slots map[string]any
		if err := httpapi.Decode(r, &slots); err != nil || slots == nil || len(slots) != 0 {
			return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		key := r.Header.Get("Idempotency-Key")
		claim.Lock()
		lease, err := consumeCLI(cliStage, key)
		claim.Unlock()
		if err != nil {
			return err
		}
		out, err := runCLI(r.Context(), argv, lease.Value)
		if err != nil {
			return err
		}
		httpapi.WriteJSON(w, out)
		return nil
	}))
	return mux, nil
}

func consumeCLI(file, key string) (wv1.CLICredential, error) {
	var lease wv1.CLICredential
	raw, err := os.ReadFile(file)
	if err != nil {
		return lease, fmt.Errorf("read CLI credential: %w", err)
	}
	if err := json.Unmarshal(raw, &lease); err != nil || key == "" || lease.Call != key || lease.Value == "" || lease.ExpiresAt <= time.Now().Unix() {
		return wv1.CLICredential{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if err := os.Remove(file); err != nil {
		return wv1.CLICredential{}, fmt.Errorf("consume CLI credential: %w", err)
	}
	return lease, nil
}

func runCLI(ctx context.Context, argv []string, value string) (_ wv1.ExecResp, retErr error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "glab-")
	if err != nil {
		return wv1.ExecResp{}, fmt.Errorf("prepare GitLab CLI config: %w", err)
	}
	defer func() { retErr = errors.Join(retErr, os.RemoveAll(dir)) }()
	cmd, err := cliCommand(ctx, argv, dir, value, credentialDirectory)
	if err != nil {
		return wv1.ExecResp{}, err
	}
	defer func() { retErr = errors.Join(retErr, closeSkillDescriptors(cmd)) }()
	cmd.Cancel, cmd.WaitDelay = killChildren, grace
	// An authorized CLI can read its credential. Return exit status only.
	if err := cmd.Start(); err != nil {
		return wv1.ExecResp{}, fmt.Errorf("start local CLI: %w", err)
	}
	err = waitCommand(ctx, cmd)
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return wv1.ExecResp{}, fmt.Errorf("local CLI command failed: %w", err)
	}
	return wv1.ExecResp{Status: "exited", ExitCode: cmd.ProcessState.ExitCode()}, reapChildren()
}

func cliCommand(ctx context.Context, argv []string, dir, value, private string) (*exec.Cmd, error) {
	config, err := json.Marshal(map[string]any{"hosts": map[string]any{"localhost": map[string]string{
		"api_protocol": "http", "token": value}}})
	if err != nil {
		return nil, fmt.Errorf("encode local GitLab config: %w", err)
	}
	file, err := makeSkillDescriptor(private, string(config))
	if err != nil {
		return nil, err
	}
	if err := os.Symlink("/proc/self/fd/3", filepath.Join(dir, "config.yml")); err != nil {
		return nil, errors.Join(fmt.Errorf("bind GitLab config descriptor: %w", err), file.Close())
	}
	cmd := hardenedCommand(ctx, argv, 1)
	cmd.ExtraFiles = []*os.File{file}
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "GLAB_CONFIG_DIR=" + dir, "GITLAB_HOST=localhost", "PATH=/usr/local/bin:/usr/bin:/bin"}
	return cmd, nil
}
