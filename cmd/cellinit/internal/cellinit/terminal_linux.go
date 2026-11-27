//go:build linux

package cellinit

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"syscall"
	"time"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

// Terminal is the worker's single terminal implementation: one-shot
// commands and interactive sessions share the hardened session engine.
type Terminal struct {
	sess *sessions
	env  map[string]string
}

func NewTerminal() *Terminal {
	return &Terminal{sess: newSessions(), env: baseTerminalEnv()}
}

func baseTerminalEnv() map[string]string {
	return map[string]string{
		"PATH":                    "/workspace/bin:/usr/local/go/bin:/usr/local/cargo/bin:/usr/local/bin:/usr/bin:/bin",
		"HOME":                    "/tmp",
		"TMPDIR":                  "/tmp",
		"USER":                    "worker",
		"SHELL":                   "/bin/bash",
		"LANG":                    "C.UTF-8",
		"TERM":                    "xterm-256color",
		"GOCACHE":                 "/cache/go",
		"GOMODCACHE":              "/cache/gomod",
		"CARGO_HOME":              "/cache/cargo",
		"RUSTUP_HOME":             "/usr/local/rustup",
		"CARGO_TARGET_DIR":        "/cache/cargo-target",
		"UV_CACHE_DIR":            "/cache/uv",
		"npm_config_cache":        "/cache/npm",
		"PYTHONDONTWRITEBYTECODE": "1",
	}
}

var errUnknownSession = herrors.New(herrors.CodeInvalid, "err.unknown-session")

func invalidSlot(slot string) error {
	return herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("slot", slot) //nolint:wrapcheck // shared error form
}

// Execute starts one command and answers within its yield window.
func (t *Terminal) Execute(ctx context.Context, req wv1.ExecReq) (wv1.ExecResp, error) {
	if !HardeningAvailable() {
		return wv1.ExecResp{}, errors.New("kernel landlock unavailable: worker refuses execution")
	}
	dir, err := resolveWorkdir(req.Workdir)
	if err != nil {
		return wv1.ExecResp{}, err
	}
	sess, err := spawnSession(ctx, req, dir, t.childEnv(req.Env))
	if err != nil {
		return wv1.ExecResp{}, err
	}
	if err := t.sess.register(sess); err != nil {
		killSessionGroup(sess, syscall.SIGKILL) //nolint:errcheck // best-effort cleanup
		return wv1.ExecResp{}, err
	}
	yield := yieldWindow(req)
	if yield <= 0 {
		return t.runningResponse(sess), nil
	}
	select {
	case <-sess.done:
		return t.finishResponse(sess, req), nil
	case <-time.After(yield):
		return t.runningResponse(sess), nil
	case <-ctx.Done():
		if sess.isRunning() {
			return wv1.ExecResp{}, fmt.Errorf("caller detached: %w", ctx.Err())
		}
		return t.finishResponse(sess, req), nil
	}
}

func resolveWorkdir(rel string) (string, error) {
	if rel == "" || rel == "." {
		return workspace, nil
	}
	cleaned := path.Clean(workspace + "/" + rel)
	if !strings.HasPrefix(cleaned, workspace) {
		return "", invalidSlot("workdir")
	}
	return cleaned, nil
}

func (t *Terminal) childEnv(extra map[string]string) []string {
	env := make([]string, 0, len(t.env)+len(extra))
	for key, value := range t.env {
		env = append(env, key+"="+value)
	}
	for key, value := range extra {
		env = append(env, key+"="+value)
	}
	return env
}

func yieldWindow(req wv1.ExecReq) time.Duration {
	if req.YieldMS > 0 {
		return time.Duration(req.YieldMS) * time.Millisecond
	}
	if req.Pty {
		return 0
	}
	return wv1.MaxYield
}

func (t *Terminal) finishResponse(sess *session, req wv1.ExecReq) wv1.ExecResp {
	sess.mu.Lock()
	code := sess.exitCode
	sess.mu.Unlock()
	resp := t.buildResponse(sess, "exited", code, timeoutHit(sess, req))
	resp.Session = sess.id
	return resp
}

func timeoutHit(sess *session, req wv1.ExecReq) bool {
	if req.TimeoutMS <= 0 || sess.exitCode == 0 {
		return false
	}
	return time.Since(sess.started) >= time.Duration(req.TimeoutMS)*time.Millisecond-sessionGrace
}

func (t *Terminal) runningResponse(sess *session) wv1.ExecResp {
	resp := t.buildResponse(sess, "running", -1, false)
	resp.Session = sess.id
	return resp
}

func (t *Terminal) buildResponse(sess *session, status string, code int, timedOut bool) wv1.ExecResp {
	data, cursor, dropped := sess.ring.snapshot(wv1.MaxOutput)
	out := string(data)
	resp := wv1.ExecResp{Status: status, ExitCode: code, Cursor: cursor, Dropped: dropped, TimedOut: timedOut, Output: out}
	if !sess.pty {
		resp.Stdout = out
	}
	resp.Truncated = dropped > 0 || cursor > wv1.MaxOutput
	return resp
}

func (t *Terminal) session(id string) (*session, error) {
	sess := t.sess.get(id)
	if sess == nil {
		return nil, errUnknownSession
	}
	return sess, nil
}

// Write feeds input or a control key and collects output for the yield window.
func (t *Terminal) Write(req wv1.WriteReq) (wv1.SessionResp, error) {
	sess, err := t.session(req.Session)
	if err != nil {
		return wv1.SessionResp{}, err
	}
	data := []byte(req.Data)
	if req.Key != "" {
		data = []byte{wv1.KeyByte(req.Key)}
	}
	if len(data) != 0 {
		if err := sess.input(data); err != nil {
			return wv1.SessionResp{}, errUnknownSession
		}
	}
	yield := time.Duration(req.YieldMS) * time.Millisecond
	if yield <= 0 {
		yield = 400 * time.Millisecond
	}
	select {
	case <-sess.done:
	case <-time.After(yield):
	}
	return readResponse(sess, req.Since), nil
}

// Read serves cursor-based ring output or a ranged spill read.
func (t *Terminal) Read(req wv1.ReadReq) (wv1.SessionResp, error) {
	sess, err := t.session(req.Session)
	if err != nil {
		return wv1.SessionResp{}, err
	}
	if req.Spill {
		return t.readSpill(sess, req)
	}
	return readResponse(sess, req.Since), nil
}

func (t *Terminal) readSpill(sess *session, req wv1.ReadReq) (wv1.SessionResp, error) {
	if sess.spill == nil {
		return wv1.SessionResp{}, errors.New("session has no spill")
	}
	maxBytes := req.MaxBytes
	if maxBytes <= 0 {
		maxBytes = 128 << 10
	}
	data, err := sess.spill.readAt(req.Offset, maxBytes)
	if err != nil {
		return wv1.SessionResp{}, fmt.Errorf("read session spill: %w", err)
	}
	end := req.Offset + uint64(len(data))
	oldest := sess.ring.total - sess.ring.held()
	missed := end < oldest && uint64(len(data)) < uint64(maxBytes)
	return wv1.SessionResp{Status: sessionStatus(sess), ExitCode: sess.exitCode,
		Output: string(data), Cursor: end, Missed: missed}, nil
}

func readResponse(sess *session, since uint64) wv1.SessionResp {
	view := sess.ring.readSince(since, wv1.MaxOutput)
	return wv1.SessionResp{Status: sessionStatus(sess), ExitCode: sess.exitCode,
		Output: string(view.data), Cursor: view.cursor, Dropped: view.dropped, Missed: view.missed}
}

func sessionStatus(sess *session) string {
	if sess.isRunning() {
		return "running"
	}
	return "exited"
}

// Close signals the session's process group; the session row is kept
// so callers can still drain its buffered output.
func (t *Terminal) Close(req wv1.CloseReq) (wv1.SessionResp, error) {
	sess := t.sess.get(req.Session)
	if sess == nil {
		return wv1.SessionResp{Status: "exited"}, nil
	}
	if sess.isRunning() {
		killSessionGroup(sess, signalFor(req.Signal)) //nolint:errcheck // gone groups are fine
		select {
		case <-sess.done:
		case <-time.After(2 * time.Second):
		}
	}
	return readResponse(sess, sess.ring.total), nil
}

func signalFor(name string) syscall.Signal {
	switch name {
	case "int":
		return syscall.SIGINT
	case "kill":
		return syscall.SIGKILL
	default:
		return syscall.SIGTERM
	}
}

// List enumerates live and recently finished sessions.
func (t *Terminal) List() wv1.ListResp {
	return wv1.ListResp{Sessions: t.sess.list()}
}
