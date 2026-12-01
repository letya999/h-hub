// terminalprobe checks the kernel errors returned to a confined worker child.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "pressure" {
		holdMemory()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := checks(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("kernel confinement verified")
}

func holdMemory() {
	const chunk = 64 << 20
	held := make([][]byte, 18)
	for i := range held {
		held[i] = make([]byte, chunk)
		for offset := 0; offset < chunk; offset += os.Getpagesize() {
			held[i][offset] = 1
		}
	}
	runtime.KeepAlive(held)
}

func checks(ctx context.Context) error {
	_, read := os.ReadFile("/run/hhub/proof-sentinel")
	write := os.WriteFile("/run/hhub/proof-write", []byte("probe"), 0o600)
	_, _, ptrace := unix.Syscall(unix.SYS_PTRACE, unix.PTRACE_TRACEME, 0, 0)
	for _, check := range []struct {
		name string
		got  error
		want error
	}{
		{"read private mount", read, unix.EACCES},
		{"write private mount", write, unix.EACCES},
		{"ptrace", ptrace, unix.EPERM},
		{"unshare", unix.Unshare(unix.CLONE_NEWUSER), unix.EPERM},
		{"mount", unix.Mount("", "/tmp", "tmpfs", 0, ""), unix.EPERM},
		{"tcp", dial(ctx, "tcp", "192.0.2.1:9"), unix.ENETUNREACH},
		{"udp", dial(ctx, "udp", "192.0.2.1:9"), unix.ENETUNREACH},
		{"dns", resolve(ctx), unix.ENETUNREACH},
	} {
		if !errors.Is(check.got, check.want) {
			return fmt.Errorf("%s expected %s, got %w", check.name, check.want.Error(), check.got)
		}
	}
	return nil
}

func dial(ctx context.Context, network, address string) error {
	connection, err := (&net.Dialer{}).DialContext(ctx, network, address)
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	if err := connection.Close(); err != nil {
		return fmt.Errorf("close probe connection: %w", err)
	}
	return nil
}

func resolve(ctx context.Context) error {
	var unreachable atomic.Bool
	resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, "udp", "192.0.2.53:53")
		if err != nil {
			if errors.Is(err, unix.ENETUNREACH) {
				unreachable.Store(true)
			}
			return nil, fmt.Errorf("dial resolver: %w", err)
		}
		return conn, nil
	}}
	_, err := resolver.LookupHost(ctx, "confined.invalid.")
	if err != nil {
		if unreachable.Load() {
			return unix.ENETUNREACH
		}
		return fmt.Errorf("resolve: %w", err)
	}
	return nil
}
