//go:build linux

package cellinit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"sync/atomic"
	"time"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

func reviewedCLIHandler(token, config string, cancel context.CancelCauseFunc) (http.Handler, error) {
	var program wv1.CLIProgram
	if len(token) < 32 || json.Unmarshal([]byte(config), &program) != nil ||
		program.Command.Validate() != nil || !program.Peer.Valid() {
		return nil, errors.New("invalid reviewed CLI worker command")
	}
	var used atomic.Bool
	mux := http.NewServeMux()
	mux.Handle("GET "+wv1.HealthPath, httpapi.Handle(token, health))
	mux.Handle("POST "+wv1.ExecPath, httpapi.Handle(token, func(w http.ResponseWriter, r *http.Request) error {
		key := r.Header.Get("Idempotency-Key")
		argv, err := reviewedCLIArgs(r, program.Command, key)
		if err != nil {
			return fmt.Errorf("bind reviewed CLI parameters: %w", err)
		}
		if !used.CompareAndSwap(false, true) {
			return herrors.New(herrors.CodeConflict, "err.machine-state")
		}
		out, err := runReviewedCLI(r.Context(), program, argv, key)
		if err != nil {
			if errors.Is(err, ErrUnclean) {
				cancel(err)
			}
			return err
		}
		httpapi.WriteJSON(w, out)
		return nil
	}))
	return mux, nil
}

func reviewedCLIArgs(r *http.Request, command wv1.CommandTemplate, key string) ([]string, error) {
	var input json.RawMessage
	if key == "" || len(key) > 128 || !HardeningAvailable() || httpapi.Decode(r, &input) != nil {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return command.Bind(input) //nolint:wrapcheck // the reviewed worker handler labels the error
}

func runReviewedCLI(ctx context.Context, p wv1.CLIProgram, argv []string, key string) (_ wv1.ExecResp, retErr error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.Command.TimeoutMillis)*time.Millisecond)
	defer cancel()
	if p.Peer.UsesProxy() {
		closeBridge, err := connectorLoopback(ctx, key)
		if err != nil {
			return wv1.ExecResp{}, err
		}
		defer closeBridge()
	}
	cmd, err := mcpCommand(ctx, wv1.MCPProgram{Argv: argv, Peer: p.Peer})
	if err != nil {
		return wv1.ExecResp{}, err
	}
	defer func() { retErr = errors.Join(retErr, closeSkillDescriptors(cmd)) }()
	out, stderr := stream{limit: p.Command.OutputBytes}, stream{limit: p.Command.OutputBytes}
	cmd.Stdout, cmd.Stderr = &out, &stderr
	cmd.Cancel, cmd.WaitDelay = killChildren, grace
	if err := cmd.Start(); err != nil {
		return wv1.ExecResp{}, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	err = waitCommand(ctx, cmd)
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) && !errors.Is(err, exec.ErrWaitDelay) {
		return wv1.ExecResp{}, fmt.Errorf("wait for reviewed CLI: %w", err)
	}
	if err := reapChildren(); err != nil {
		return wv1.ExecResp{}, fmt.Errorf("%w: %w", ErrUnclean, err)
	}
	return wv1.ExecResp{Status: "exited", ExitCode: cmd.ProcessState.ExitCode(), Stdout: string(out.buf), Stderr: string(stderr.buf),
		Truncated: out.truncated || stderr.truncated, TimedOut: errors.Is(ctx.Err(), context.DeadlineExceeded)}, nil
}
