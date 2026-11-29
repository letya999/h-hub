//go:build linux

package cellinit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"syscall"
	"time"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/proctree"
)

// MCPHandler starts only the reviewed command passed by spawn-controller.
func MCPHandler(token string, argv []string) (http.Handler, error) {
	if len(token) < 32 || len(argv) == 0 {
		return nil, errors.New("missing MCP generation or command")
	}
	m := &mcpBridge{argv: argv, slot: make(chan struct{}, 1), seen: make(map[string]bool)}
	mux := http.NewServeMux()
	mux.Handle("GET "+wv1.HealthPath, httpapi.Handle(token, health))
	mux.Handle("POST "+wv1.MCPPath, httpapi.Handle(token, m.serve))
	return mux, nil
}

type mcpBridge struct {
	slot   chan struct{}
	argv   []string
	mu     sync.Mutex
	seen   map[string]bool
	active bool
}

func (m *mcpBridge) reserve(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case key == "" || len(key) > 128:
		return herrors.New(herrors.CodeInvalid, "err.missing-input")
	case m.seen[key]:
		return herrors.New(herrors.CodeConflict, "err.machine-state")
	case m.active || len(m.seen) >= 4096:
		return herrors.New(herrors.CodeCapacity, "err.worker-capacity")
	}
	m.active = true
	m.seen[key] = true
	return nil
}

func (m *mcpBridge) serve(w http.ResponseWriter, r *http.Request) error {
	if r.Header.Get("Upgrade") != wv1.MCPProtocol || !HardeningAvailable() {
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	select {
	case m.slot <- struct{}{}:
		defer func() { <-m.slot }()
	case <-r.Context().Done():
		return fmt.Errorf("wait for worker stdio: %w", r.Context().Err())
	}
	if err := m.reserve(r.Header.Get("Idempotency-Key")); err != nil {
		return err
	}
	defer func() {
		m.mu.Lock()
		m.active = false
		m.mu.Unlock()
	}()
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return fmt.Errorf("open MCP stdio: %w", err)
	}
	defer conn.Close() //nolint:errcheck // close upgraded connection after child exit
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	at, _ := ctx.Deadline()
	if err := conn.SetDeadline(at); err != nil {
		fmt.Fprintln(os.Stderr, "MCP stream deadline failed")
		return nil
	}
	if _, err := fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: %s\r\n\r\n", wv1.MCPProtocol); err != nil {
		fmt.Fprintln(os.Stderr, "MCP handshake write failed")
		return nil
	}
	if err := rw.Flush(); err != nil {
		fmt.Fprintln(os.Stderr, "MCP handshake flush failed")
		return nil
	}
	runMCP(ctx, m.argv, rw.Reader, conn)
	return nil
}

func runMCP(ctx context.Context, argv []string, input io.Reader, output io.Writer) {
	cmd := hardenedCommand(ctx, argv, 0)
	cmd.Dir = "/workspace"
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/tmp", "TMPDIR=/tmp"}
	cmd.SysProcAttr = proctree.GroupedSysProcAttr()
	cmd.Cancel = func() error { return proctree.KillGroup(cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	cmd.Stdout = output
	pipe, err := cmd.StdinPipe()
	if err != nil {
		fmt.Fprintln(os.Stderr, "MCP stdin unavailable")
		return
	}
	defer pipe.Close() //nolint:errcheck // also closed when the peer sends EOF
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "MCP worker failed to start")
		return
	}
	go func() {
		if _, err := io.Copy(pipe, input); err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "MCP input closed")
		}
		pipe.Close() //nolint:errcheck // EOF to the child
	}()
	if err := cmd.Wait(); err != nil {
		fmt.Fprintln(os.Stderr, "MCP worker stopped with an error")
	}
	if err := proctree.KillGroup(cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		fmt.Fprintln(os.Stderr, "MCP worker group cleanup failed")
	}
}
