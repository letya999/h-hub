package svc

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"os/exec"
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

type commandBuffer struct {
	bytes.Buffer
	limit    int
	overflow bool
}

func (b *commandBuffer) Write(p []byte) (int, error) {
	if len(p)+b.Len() > b.limit {
		b.overflow = true
		return 0, io.ErrShortWrite
	}
	return b.Buffer.Write(p) //nolint:wrapcheck // preserve the writer's exact result
}

func commandOutput(cmd *exec.Cmd) (ev1.CommandResult, error) {
	out := commandBuffer{limit: 64 << 10}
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
