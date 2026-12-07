//go:build linux

package cellinit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

func reviewedCLIHandler(token, config string, cancel context.CancelCauseFunc) (http.Handler, error) {
	var program wv1.CLIProgram
	if len(token) < 32 || json.Unmarshal([]byte(config), &program) != nil ||
		program.Command.Validate() != nil || !wv1.ValidCredentialEnvironment(program.CredentialEnv) {
		return nil, errors.New("invalid reviewed CLI worker command")
	}
	var used atomic.Bool
	mux := http.NewServeMux()
	credential, err := credentialRoutes(mux, token, program.CredentialEnv)
	if err != nil {
		return nil, err
	}
	mux.Handle("POST "+wv1.ExecPath, httpapi.Handle(token, func(w http.ResponseWriter, r *http.Request) error {
		key := r.Header.Get("Idempotency-Key")
		argv, err := reviewedCLIArgs(r, program.Command, key)
		if err != nil {
			return fmt.Errorf("bind reviewed CLI parameters: %w", err)
		}
		if !used.CompareAndSwap(false, true) {
			return herrors.New(herrors.CodeConflict, "err.machine-state")
		}
		value, err := credential.open(r)
		if err != nil {
			return err
		}
		defer clear(value)
		out, err := runReviewedCLI(r.Context(), program, argv, value)
		if errors.Is(err, ErrUnclean) {
			cancel(err)
		}
		return replyCommand(w, out, err)
	}))
	return mux, nil
}

func reviewedCLIArgs(r *http.Request, command wv1.CommandTemplate, key string) ([]string, error) {
	var input json.RawMessage
	if key == "" || len(key) > 128 || !HardeningAvailable() || httpapi.Decode(r, &input) != nil {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	wrappedValue, operationErr := command.Bind(input)
	return wrappedValue, herrors.Context("reviewed cli args", operationErr)
}

func runReviewedCLI(ctx context.Context, p wv1.CLIProgram, argv []string, credential []byte) (wv1.ExecResp, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.Command.TimeoutMillis)*time.Millisecond)
	defer cancel()
	cmd, err := mcpCommand(ctx, wv1.MCPProgram{Argv: argv, CredentialEnv: p.CredentialEnv}, credential)
	if err != nil {
		return wv1.ExecResp{}, err
	}
	out, stderr := stream{limit: p.Command.OutputBytes}, stream{limit: p.Command.OutputBytes}
	cmd.Stdout, cmd.Stderr = &out, &stderr
	cmd.Cancel, cmd.WaitDelay = killChildren, grace
	if err := cmd.Start(); err != nil {
		return wv1.ExecResp{}, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	if err := finishCommand(ctx, cmd); err != nil {
		return wv1.ExecResp{}, err
	}
	_, values, err := workerCredentialValues(p.CredentialEnv, credential)
	if err != nil {
		return wv1.ExecResp{}, err
	}
	if workerValuesReflected(out.buf, values) || workerValuesReflected(stderr.buf, values) {
		return wv1.ExecResp{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	result := commandOutput(ctx, cmd, out, stderr)
	result.Status = "exited"
	return result, nil
}
