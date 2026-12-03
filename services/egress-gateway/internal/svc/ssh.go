package svc

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"golang.org/x/crypto/ssh"
)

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

func (c Credentials) sshExec(ctx context.Context, r ev1.SSHRequest) (ev1.SSHResult, error) {
	argv, err := r.ReviewedArgv()
	if err != nil {
		return ev1.SSHResult{}, fmt.Errorf("review SSH command: %w", err)
	}
	lease := cv1.AcquireConnectorReq{Binding: r.Binding, Verify: r.Verify, Destination: r.Command.Address(), Operation: r.Command.Tool}
	return withConnectorLease(ctx, c, lease, func(fields map[string]string) (ev1.SSHResult, error) {
		return c.runSSH(ctx, r.Command, argv, fields[ev1.SSHPrivateKeyField])
	})
}

func (c Credentials) runSSH(ctx context.Context, command ev1.SSHCommand, argv []string, encoded string) (ev1.SSHResult, error) {
	signer, err := sshPrivateSigner(encoded)
	if err != nil {
		return ev1.SSHResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(command.Launch.TimeoutMillis)*time.Millisecond)
	defer cancel()
	addrs, err := sshAddresses(ctx, command.Host, c.PrivateSSH[command.Address()])
	if err != nil {
		return ev1.SSHResult{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	conn, err := dialAddresses(ctx, "tcp", strconv.Itoa(command.Port), addrs)
	if err != nil {
		return ev1.SSHResult{}, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	return runReviewedSSH(ctx, conn, command, signer, argv)
}

func sshPrivateSigner(encoded string) (ssh.Signer, error) {
	raw, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(raw) == 0 || len(raw) > 8192 {
		return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	defer clear(raw)
	signer, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return signer, nil
}

func sshAddresses(ctx context.Context, host string, allowPrivate bool) ([]netip.Addr, error) {
	if !allowPrivate {
		return resolvePublic(ctx, host)
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addresses) == 0 || slices.ContainsFunc(addresses, func(ip netip.Addr) bool { return !ip.Unmap().IsPrivate() }) {
		return nil, fmt.Errorf("private SSH peer did not resolve to private addresses")
	}
	return addresses, nil
}

func runReviewedSSH(ctx context.Context, conn net.Conn, command ev1.SSHCommand, signer ssh.Signer,
	argv []string) (_ ev1.SSHResult, retErr error) {
	defer func() {
		if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			retErr = errors.Join(retErr, herrors.New(herrors.CodeUnavailable, "err.unavailable"))
		}
	}()
	deadline, ok := ctx.Deadline()
	if !ok || conn.SetDeadline(deadline) != nil {
		return ev1.SSHResult{}, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	key, algorithms, err := command.PinnedHostKey()
	if err != nil {
		return ev1.SSHResult{}, fmt.Errorf("validate SSH host key: %w", err)
	}
	config := &ssh.ClientConfig{User: command.User, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.FixedHostKey(key), HostKeyAlgorithms: algorithms}
	secured, incoming, requests, err := ssh.NewClientConn(conn, command.Address(), config)
	if err != nil {
		return ev1.SSHResult{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	client := ssh.NewClient(secured, incoming, requests)
	if len(argv) == 0 {
		return ev1.SSHResult{}, nil
	}
	return sshCommandResult(client, argv, command.Launch.OutputBytes)
}

func sshCommandResult(client *ssh.Client, argv []string, limit int) (ev1.SSHResult, error) {
	session, err := client.NewSession()
	if err != nil {
		return ev1.SSHResult{}, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	stdout, stderr := commandBuffer{limit: limit}, commandBuffer{limit: limit}
	session.Stdout, session.Stderr = &stdout, &stderr
	err = session.Run(sshArgumentLine(argv))
	var failed *ssh.ExitError
	if stdout.overflow || stderr.overflow || (err != nil && !errors.As(err, &failed)) {
		return ev1.SSHResult{}, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	result := ev1.SSHResult{Stdout: stdout.String(), Stderr: stderr.String()}
	if failed != nil {
		result.ExitCode = failed.ExitStatus()
	}
	return result, nil
}

func sshArgumentLine(argv []string) string {
	quoted := make([]string, len(argv))
	for i, argument := range argv {
		quoted[i] = "'" + strings.ReplaceAll(argument, "'", "'\"'\"'") + "'"
	}
	return strings.Join(quoted, " ")
}
