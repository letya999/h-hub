//go:build linux

package cellinit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

// Handler exposes the same authenticated API on the worker listener.
func Handler(token string, abort func(error)) (http.Handler, error) {
	return newHandler(token, abort, Run)
}

func newHandler(token string, abort func(error), execute func(context.Context, wv1.ExecReq) (wv1.ExecResp, error)) (http.Handler, error) {
	if len(token) < 32 || strings.ContainsAny(token, " \r\n\t") || abort == nil {
		return nil, errors.New("missing generation token")
	}
	term := NewTerminal()
	c := cell{active: make(chan struct{}, 1), abort: abort, execute: execute, terminal: term, seen: make(map[string]struct{})}
	mux := http.NewServeMux()
	mux.Handle("POST "+wv1.ExecPath, httpapi.Handle(token, c.exec))
	mux.Handle("POST "+wv1.WritePath, httpapi.Handle(token, terminalOperation(wv1.DecodeWrite, term.Write)))
	mux.Handle("POST "+wv1.ReadPath, httpapi.Handle(token, terminalOperation(wv1.DecodeRead, term.Read)))
	mux.Handle("POST "+wv1.ClosePath, httpapi.Handle(token, terminalOperation(wv1.DecodeClose, term.Close)))
	mux.Handle("POST "+wv1.ListPath, httpapi.Handle(token, func(w http.ResponseWriter, _ *http.Request) error {
		httpapi.WriteJSON(w, term.List())
		return nil
	}))
	mux.Handle("GET "+wv1.HealthPath, httpapi.Handle(token, health))
	return mux, nil
}

type cell struct {
	active   chan struct{}
	execute  func(context.Context, wv1.ExecReq) (wv1.ExecResp, error)
	terminal *Terminal
	abort    func(error)
	failed   atomic.Bool
	seen     map[string]struct{}
	seenMu   sync.Mutex
}

func (c *cell) exec(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, wv1.MaxBody)
	req, err := wv1.Decode(r.Body)
	if err != nil {
		return fmt.Errorf("decode command: %w", err)
	}
	if req.Skill != nil {
		return c.execSkill(w, r, req)
	}
	if err := c.acceptRequest(r.Header.Get("Idempotency-Key")); err != nil {
		return err
	}
	res, err := c.terminal.Execute(r.Context(), req)
	return replyCommand(w, res, err)
}

func (c *cell) execSkill(w http.ResponseWriter, r *http.Request, req wv1.ExecReq) error {
	select {
	case c.active <- struct{}{}:
		defer func() { <-c.active }()
	default:
		return herrors.New(herrors.CodeConflict, "err.machine-state")
	}
	if c.failed.Load() {
		return herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	if err := c.acceptRequest(r.Header.Get("Idempotency-Key")); err != nil {
		return err
	}
	credentials, err := skillCredentials(req, r.Header.Get("Idempotency-Key"))
	if err != nil {
		return fmt.Errorf("authorize skill credential use: %w", err)
	}
	req.Credentials = credentials
	res, err := c.execute(r.Context(), req)
	if errors.Is(err, ErrUnclean) {
		c.failed.Store(true)
		c.abort(err)
	}
	return replyCommand(w, res, err)
}

func terminalOperation[Q, A any](decode func(io.Reader) (Q, error), apply func(Q) (A, error)) httpapi.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		req, err := decode(http.MaxBytesReader(w, r.Body, wv1.MaxBody))
		if err != nil {
			return fmt.Errorf("decode terminal request: %w", err)
		}
		res, err := apply(req)
		return replyCommand(w, res, err)
	}
}

func replyCommand(w http.ResponseWriter, res any, err error) error {
	if err != nil {
		return fmt.Errorf("worker command: %w", err)
	}
	httpapi.WriteJSON(w, res)
	return nil
}

func (c *cell) acceptRequest(key string) error {
	c.seenMu.Lock()
	defer c.seenMu.Unlock()
	replay := herrors.New(herrors.CodeUncertain, "err.terminal-uncertain")
	replay.Retryable = false
	return acceptRequest(c.seen, key, replay)
}

func acceptRequest(seen map[string]struct{}, key string, replay error) error {
	if key == "" || len(key) > 128 {
		return herrors.New(herrors.CodeInvalid, "err.missing-input")
	}
	if _, found := seen[key]; found {
		return replay
	}
	if len(seen) >= 4096 {
		return herrors.New(herrors.CodeCapacity, "err.worker-capacity")
	}
	seen[key] = struct{}{}
	return nil
}

func health(w http.ResponseWriter, _ *http.Request) error {
	httpapi.WriteJSON(w, map[string]string{"status": "ok"})
	return nil
}
