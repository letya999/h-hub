package v1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

// CallCLI runs the reviewed worker argv with its empty input object.
func CallCLI(ctx context.Context, slot int, token, key string, args json.RawMessage) (json.RawMessage, error) {
	var slots map[string]json.RawMessage
	if err := json.Unmarshal(args, &slots); err != nil || slots == nil || len(slots) != 0 {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	peer := NewHTTPClient(SocketPath(slot), token, time.Minute)
	var result json.RawMessage
	if err := peer.DoLimit(ctx, httpapi.Call{Method: http.MethodPost, Path: ExecPath, Key: key,
		Req: slots, Resp: &result, Limit: MaxBody}); err != nil {
		return nil, fmt.Errorf("invoke local CLI worker: %w", err)
	}
	return result, nil
}

// ProbeCLI requires the reviewed command to exit successfully.
func ProbeCLI(ctx context.Context, slot int, token, key string) error {
	raw, err := CallCLI(ctx, slot, token, key, json.RawMessage(`{}`))
	if err != nil {
		return err
	}
	var result ExecResp
	if err := json.Unmarshal(raw, &result); err != nil {
		return fmt.Errorf("decode CLI connector probe: %w", err)
	}
	if result.Status != "exited" || result.ExitCode != 0 || result.TimedOut {
		return fmt.Errorf("CLI connector probe did not exit successfully")
	}
	return nil
}
