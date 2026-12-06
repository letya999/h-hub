//go:build linux

package cellinit

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/proctree"
)

func WorkerHandler(token string, args []string, cancel context.CancelCauseFunc) (http.Handler, error) {
	if len(args) == 0 {
		return Handler(token, cancel)
	}
	program := wv1.MCPProgram{Argv: args[1:]}
	switch args[0] {
	case "cli":
		return CLIHandler(token, args[1:])
	case "cli-reviewed":
		if len(args) != 2 {
			return nil, errors.New("missing reviewed CLI command")
		}
		return reviewedCLIHandler(token, args[1], cancel)
	case "mcp-reviewed":
		program = wv1.MCPProgram{}
		if len(args) != 2 || json.Unmarshal([]byte(args[1]), &program) != nil {
			return nil, errors.New("invalid reviewed STDIO command")
		}
	case "mcp":
	default:
		return nil, errors.New("invalid worker command")
	}
	if !program.Valid() {
		return nil, errors.New("missing MCP generation or command")
	}
	mux := http.NewServeMux()
	credential, err := credentialRoutes(mux, token, program.CredentialEnv)
	if err != nil {
		return nil, err
	}
	m := &mcpBridge{program: program, slot: make(chan struct{}, 1), seen: make(map[string]struct{}), credential: credential}
	mux.Handle("POST "+wv1.MCPPath, httpapi.Handle(token, m.serve))
	return mux, nil
}

type mcpBridge struct {
	slot       chan struct{}
	program    wv1.MCPProgram
	seen       map[string]struct{}
	credential *workerCredential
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
	if err := acceptRequest(m.seen, r.Header.Get("Idempotency-Key"), herrors.New(herrors.CodeConflict, "err.machine-state")); err != nil {
		return err
	}
	value, err := m.credential.open(r)
	if err != nil {
		return err
	}
	defer clear(value)
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return fmt.Errorf("open MCP stdio: %w", err)
	}
	defer conn.Close() //nolint:errcheck // close upgraded connection after child exit
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	at, _ := ctx.Deadline()
	if err := conn.SetDeadline(at); err != nil {
		return fmt.Errorf("bound MCP stream: %w", err)
	}
	_, err = fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: %s\r\n\r\n", wv1.MCPProtocol)
	if err != nil || rw.Flush() != nil {
		fmt.Fprintln(os.Stderr, "MCP handshake failed")
		return nil
	}
	if err := runMCP(ctx, m.program, rw.Reader, conn, value); err != nil {
		fmt.Fprintln(os.Stderr, "MCP command or process cleanup failed")
	}
	return nil
}

func runMCP(ctx context.Context, program wv1.MCPProgram, input io.Reader, output io.Writer, value []byte) error {
	cmd, err := mcpCommand(ctx, program, value)
	if err != nil {
		return err
	}
	cmd.SysProcAttr = proctree.GroupedSysProcAttr()
	cmd.Cancel = func() error { return proctree.KillGroup(cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	cmd.Stdout = output
	if len(value) != 0 {
		_, values, err := workerCredentialValues(program.CredentialEnv, value)
		if err != nil {
			return err
		}
		finish := protectMCPOutput(cmd, output, values)
		defer finish()
	}
	pipe, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("prepare MCP input: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return errors.Join(fmt.Errorf("start MCP worker: %w", err), pipe.Close())
	}
	go func() {
		if _, err := io.Copy(pipe, input); err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "MCP input closed")
		}
		pipe.Close() //nolint:errcheck // EOF to the child
	}()
	waitErr := cmd.Wait()
	cleanup := proctree.KillGroup(cmd.Process.Pid, syscall.SIGKILL)
	if errors.Is(cleanup, syscall.ESRCH) {
		cleanup = nil
	}
	return errors.Join(waitErr, cleanup)
}

func protectMCPOutput(cmd *exec.Cmd, output io.Writer, values []string) func() {
	r, w := io.Pipe()
	cmd.Stdout = w
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer r.Close() //nolint:errcheck // release child stdout on refusal
		reader := bufio.NewScanner(r)
		reader.Buffer(nil, 256<<10)
		for reader.Scan() && !workerValuesReflected(reader.Bytes(), values) {
			if _, err := output.Write(append(reader.Bytes(), '\n')); err != nil {
				return
			}
		}
	}()
	return func() {
		w.Close() //nolint:errcheck // signal end of child stdout
		<-done
	}
}

func workerValuesReflected(raw []byte, values []string) bool {
	return slices.ContainsFunc(values, func(value string) bool { return workerValueReflected(raw, value) })
}

func workerValueReflected(raw []byte, value string) bool {
	if value == "" {
		return false
	}
	quoted, err := json.Marshal(value)
	return err != nil || bytes.Contains(raw, []byte(value)) || bytes.Contains(raw, quoted[1:len(quoted)-1])
}

func mcpCommand(ctx context.Context, program wv1.MCPProgram, credential []byte) (*exec.Cmd, error) {
	argv, pathEnv := mcpPath(program.Argv)
	cmd := hardenedCommand(ctx, argv, 0)
	entries := os.Environ()
	env, err := wv1.MCPEnvironment(program.Environment, entries)
	if err != nil {
		return nil, fmt.Errorf("read reviewed STDIO environment: %w", err)
	}
	cmd.Env = append([]string{pathEnv, "HOME=/tmp", "TMPDIR=/tmp"}, env...)
	for _, entry := range entries {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "https_proxy", "HTTPS_PROXY", "http_proxy", "HTTP_PROXY", "NODE_USE_ENV_PROXY":
			cmd.Env = append(cmd.Env, entry)
		}
	}
	names, values, err := workerCredentialValues(program.CredentialEnv, credential)
	if err != nil {
		return nil, err
	}
	for i, name := range names {
		if values[i] != "" {
			cmd.Env = append(cmd.Env, name+"="+values[i])
		}
	}
	return cmd, nil
}

func workerCredentialValues(environment string, raw []byte) ([]string, []string, error) {
	if environment == "" {
		return nil, nil, nil
	}
	names := strings.Split(environment, ",")
	values := []string{string(raw)}
	if len(names) > 1 && json.Unmarshal(raw, &values) != nil {
		return nil, nil, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if len(values) != len(names) || len(names) == 1 && values[0] == "" || slices.ContainsFunc(values, func(value string) bool {
		return strings.ContainsRune(value, 0)
	}) {
		return nil, nil, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return names, values, nil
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

type workerCredential struct {
	key    *ecdh.PrivateKey
	issuer ed25519.PublicKey
}

func credentialRoutes(mux *http.ServeMux, token string, credentialEnv string) (*workerCredential, error) {
	if credentialEnv == "" {
		mux.Handle("GET "+wv1.HealthPath, httpapi.Handle(token, health))
		return nil, nil
	}
	selected, err := wv1.MCPEnvironment([]string{wv1.WorkerCredentialIssuer}, os.Environ())
	if err != nil {
		return nil, fmt.Errorf("load worker credential issuer: %w", err)
	}
	_, encoded, _ := strings.Cut(selected[0], "=")
	issuer, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil || len(issuer) != ed25519.PublicKeySize {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate worker recipient: %w", err)
	}
	c := &workerCredential{key: key, issuer: issuer}
	mux.Handle("GET "+wv1.HealthPath, httpapi.Handle(token, func(w http.ResponseWriter, _ *http.Request) error {
		httpapi.WriteJSON(w, struct{ Public []byte }{key.PublicKey().Bytes()})
		return nil
	}))
	return c, nil
}

func (c *workerCredential) open(r *http.Request) ([]byte, error) {
	if c == nil {
		return nil, nil
	}
	value, err := cv1.OpenWorkerValue(c.key, c.issuer, r.Header.Get(wv1.WorkerCredentialHeader),
		r.Header.Get("Idempotency-Key"), time.Now())
	if err != nil {
		return nil, fmt.Errorf("open worker credential: %w", err)
	}
	return value, nil
}
