package svc

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/proctree"
)

func (c Credentials) gitRead(ctx context.Context, r ev1.Command) (ev1.CommandResult, error) {
	if !r.ValidCLI() {
		return ev1.CommandResult{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return withCredential(ctx, c, r.Provider, func(token string) (ev1.CommandResult, error) {
		return readGitHead(ctx, r, token)
	})
}

func readGitHead(ctx context.Context, r ev1.Command, token string) (ev1.CommandResult, error) {
	host := r.GitHost()
	addresses, err := resolvePublic(ctx, host)
	if err != nil {
		return ev1.CommandResult{}, fmt.Errorf("resolve reviewed Git peer: %w", err)
	}
	ip := addresses[0].String()
	if addresses[0].Is6() {
		ip = "[" + ip + "]"
	}
	user := "x-access-token"
	if r.Provider == "gitlab" {
		user = "oauth2"
	}
	header := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+token))
	cmd := exec.CommandContext(ctx, "/usr/bin/git",
		"-c", "protocol.allow=never", "-c", "protocol.https.allow=always", "-c", "http.followRedirects=false",
		"-c", "http.curloptResolve="+host+":443:"+ip, "ls-remote", "--exit-code", "https://"+host+"/"+r.Repo+".git", "HEAD")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader", "GIT_CONFIG_VALUE_0=" + header}
	cmd.Dir = "/"
	return commandOutput(cmd)
}

func (c Credentials) sshExec(ctx context.Context, r ev1.Command) (ev1.CommandResult, error) {
	if !r.ValidSSH() {
		return ev1.CommandResult{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return withCredential(ctx, c, "ssh", func(value string) (ev1.CommandResult, error) {
		var key struct{ Host, User, PrivateKey string }
		if err := json.Unmarshal([]byte(value), &key); err != nil || key.Host != r.Host || key.User != r.User || key.PrivateKey == "" {
			return ev1.CommandResult{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		return readSSHTime(ctx, r, key.PrivateKey)
	})
}

func readSSHTime(ctx context.Context, r ev1.Command, key string) (ev1.CommandResult, error) {
	addresses, err := resolvePublic(ctx, r.Host)
	if err != nil {
		return ev1.CommandResult{}, fmt.Errorf("resolve reviewed SSH peer: %w", err)
	}
	dir, err := os.MkdirTemp("/dev/shm", "hhub-ssh-")
	if err != nil {
		return ev1.CommandResult{}, fmt.Errorf("prepare SSH credential directory: %w", err)
	}
	defer os.RemoveAll(dir) //nolint:errcheck // unique private temporary directory
	identity, peers := filepath.Join(dir, "identity"), filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(identity, []byte(key), 0o600); err != nil {
		return ev1.CommandResult{}, fmt.Errorf("prepare SSH credential: %w", err)
	}
	if err := os.WriteFile(peers, []byte("hhub-reviewed "+r.HostKey+"\n"), 0o600); err != nil {
		return ev1.CommandResult{}, fmt.Errorf("prepare reviewed SSH host key: %w", err)
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/ssh", "-F", "/dev/null", "-T", "-n", "-p", "22",
		"-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "HostKeyAlias=hhub-reviewed",
		"-o", "StrictHostKeyChecking=yes", "-o", "GlobalKnownHostsFile=/dev/null", "-o", "UserKnownHostsFile="+peers,
		"-o", "UpdateHostKeys=no", "-o", "IdentityAgent=none", "-o", "IdentitiesOnly=yes", "-o", "ClearAllForwardings=yes",
		"-i", identity, "-l", r.User, "--", addresses[0].String(), "date -u +%Y-%m-%dT%H:%M:%SZ")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir}
	return commandOutput(cmd)
}

type commandBuffer struct{ bytes.Buffer }

func (b *commandBuffer) Write(p []byte) (int, error) {
	if len(p)+b.Len() > 64<<10 {
		return 0, io.ErrShortWrite
	}
	return b.Buffer.Write(p) //nolint:wrapcheck // preserve the writer's exact result
}

func commandOutput(cmd *exec.Cmd) (ev1.CommandResult, error) {
	var out commandBuffer
	cmd.SysProcAttr = proctree.GroupedSysProcAttr()
	cmd.Cancel = func() error { return proctree.KillGroup(cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return ev1.CommandResult{}, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	return ev1.CommandResult{Output: strings.TrimSpace(out.String())}, nil
}
