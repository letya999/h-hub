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
	"strings"
	"sync"
	"syscall"
	"time"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/proctree"
)

func WorkerCommand(args []string) bool {
	if len(args) == 0 {
		return true
	}
	switch args[0] {
	case "mcp", "cli":
		return len(args) >= 2
	case "cli-reviewed", "mcp-reviewed":
		return len(args) == 2
	case "mcp-peer":
		return len(args) >= 3 && validPeerCommand(args[1], wv1.PeerBinding{Credential: args[1]})
	default:
		return false
	}
}

func validPeerCommand(required string, binding wv1.PeerBinding) bool {
	return required != "" && binding.Valid()
}

func WorkerHandler(token string, args []string, cancel context.CancelCauseFunc) (http.Handler, error) {
	if len(args) == 0 {
		return Handler(token, cancel)
	}
	switch args[0] {
	case "cli":
		return CLIHandler(token, args[1:])
	case "cli-reviewed":
		return reviewedCLIHandler(token, args[1], cancel)
	case "mcp-reviewed":
		var program wv1.MCPProgram
		if len(args) != 2 || json.Unmarshal([]byte(args[1]), &program) != nil || !program.Valid() {
			return nil, errors.New("invalid reviewed STDIO command")
		}
		return MCPHandler(token, program)
	case "mcp-peer":
		return MCPHandler(token, wv1.MCPProgram{Argv: args[2:], Peer: wv1.PeerBinding{Credential: args[1]}})
	default:
		return MCPHandler(token, wv1.MCPProgram{Argv: args[1:]})
	}
}

// MCPHandler starts only the reviewed command passed by spawn-controller.
func MCPHandler(token string, program wv1.MCPProgram) (http.Handler, error) {
	if len(token) < 32 || len(program.Argv) == 0 || !program.Peer.Valid() {
		return nil, errors.New("missing MCP generation or command")
	}
	m := &mcpBridge{program: program, slot: make(chan struct{}, 1), seen: make(map[string]bool)}
	mux := http.NewServeMux()
	mux.Handle("GET "+wv1.HealthPath, httpapi.Handle(token, health))
	mux.Handle("POST "+wv1.MCPPath, httpapi.Handle(token, m.serve))
	return mux, nil
}

type mcpBridge struct {
	slot    chan struct{}
	program wv1.MCPProgram
	mu      sync.Mutex
	seen    map[string]bool
	active  bool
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
	runMCP(ctx, m.program, rw.Reader, conn)
	return nil
}

func runMCP(ctx context.Context, program wv1.MCPProgram, input io.Reader, output io.Writer) {
	cmd, err := mcpCommand(ctx, program)
	if err != nil {
		fmt.Fprintln(os.Stderr, "MCP worker could not prepare its credential file")
		return
	}
	defer func() {
		if err := closeSkillDescriptors(cmd); err != nil {
			fmt.Fprintln(os.Stderr, "MCP worker could not close its credential file")
		}
	}()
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

func mcpCommand(ctx context.Context, program wv1.MCPProgram) (*exec.Cmd, error) {
	argv, pathEnv := mcpPath(program.Argv)
	cmd := hardenedCommand(ctx, argv, 0)
	env, err := wv1.MCPEnvironment(program.Environment, os.Environ())
	if err != nil {
		return nil, fmt.Errorf("read reviewed STDIO environment: %w", err)
	}
	cmd.Env = append([]string{pathEnv, "HOME=/tmp", "TMPDIR=/tmp"}, env...)
	credentials, err := readCredentialEnv(program.Peer)
	if err != nil {
		return nil, err
	}
	cmd.Env = append(cmd.Env, credentials...)
	return cmd, nil
}

// readCredentialEnv maps the slot credential lease file onto exactly the
// environment names the reviewed recipe declared. The file is written by
// tool-hub through the host side of the worker slot before the first use;
// a connector declared with credentials cannot start without it.
func readCredentialEnv(peer wv1.PeerBinding) ([]string, error) {
	names := peer.Credentials()
	if len(names) == 0 {
		return nil, nil
	}
	raw, err := os.ReadFile(wv1.CredentialEnvFile(wv1.WorkerSocket))
	if err != nil {
		return nil, fmt.Errorf("read connector credential lease: %w", err)
	}
	var values map[string]string
	if err := json.Unmarshal(raw, &values); err != nil || len(values) > 8 {
		return nil, errors.New("decode connector credential lease")
	}
	var out []string
	for _, name := range names {
		value := values[name]
		if value == "" || strings.IndexByte(value, 0) >= 0 {
			return nil, errors.New("connector credential lease misses a declared environment value")
		}
		out = append(out, name+"="+value)
	}
	return out, nil
}

func mcpPath(argv []string) ([]string, string) {
	pathEnv := "PATH=/usr/local/bin:/usr/bin:/bin"
	// The catalog encodes OCI PATH as an env prefix. Some images have no env binary.
	if len(argv) >= 3 && argv[0] == "/usr/bin/env" && strings.HasPrefix(argv[1], "PATH=") &&
		argv[2] != "" && !strings.HasPrefix(argv[2], "-") && !strings.ContainsRune(argv[2], '=') {
		pathEnv, argv = argv[1], argv[2:]
	}
	return argv, pathEnv
}
