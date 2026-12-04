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
	case "mcp-peer-url":
		return len(args) >= 4 && validPeerCommand(args[2], wv1.PeerBinding{Credential: args[1], URL: args[2]})
	case "mcp-peer-file":
		return len(args) >= 6 && validPeerCommand(args[3], peerFileBinding(args))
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
	case "mcp-peer-url":
		return MCPHandler(token, wv1.MCPProgram{Argv: args[3:], Peer: wv1.PeerBinding{Credential: args[1], URL: args[2]}})
	case "mcp-peer-file":
		return MCPHandler(token, wv1.MCPProgram{Argv: args[5:], Peer: peerFileBinding(args)})
	default:
		return MCPHandler(token, wv1.MCPProgram{Argv: args[1:]})
	}
}

func peerFileBinding(args []string) wv1.PeerBinding {
	return wv1.PeerBinding{Credential: args[1], URL: args[2], FileEnv: args[3], JSONKey: args[4]}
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
	if m.program.Peer.UsesProxy() {
		closeBridge, err := connectorLoopback(ctx, r.Header.Get("Idempotency-Key"))
		if err != nil {
			fmt.Fprintln(os.Stderr, "Connector worker bridge failed to start")
			return nil
		}
		defer closeBridge()
	}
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
	peer := program.Peer
	files := 0
	if peer.FileEnv != "" {
		files = 1
	}
	cmd := hardenedCommand(ctx, argv, files)
	env, err := wv1.MCPEnvironment(program.Environment, os.Environ())
	if err != nil {
		return nil, fmt.Errorf("read reviewed STDIO environment: %w", err)
	}
	cmd.Env = append([]string{pathEnv, "HOME=/tmp", "TMPDIR=/tmp"}, env...)
	for _, field := range peer.Credentials() {
		cmd.Env = append(cmd.Env, field+"=hhub-placeholder")
	}
	if peer.URL != "" {
		cmd.Env = append(cmd.Env, peer.URL+"=http://"+wv1.PeerLoopback)
	}
	if files != 0 {
		if err := setConnectorPeerFile(cmd, peer, credentialDirectory); err != nil {
			return nil, err
		}
	}
	return cmd, nil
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

func setConnectorPeerFile(cmd *exec.Cmd, peer wv1.PeerBinding, dir string) error {
	value := "hhub-placeholder"
	if peer.JSONKey != "" {
		raw, err := json.Marshal(map[string]string{peer.JSONKey: value})
		if err != nil {
			return fmt.Errorf("encode connector file: %w", err)
		}
		value = string(raw)
	}
	file, err := makeSkillDescriptor(dir, value)
	if err != nil {
		return err
	}
	cmd.ExtraFiles = []*os.File{file}
	cmd.Env = append(cmd.Env, peer.FileEnv+"=/proc/self/fd/3")
	return nil
}
