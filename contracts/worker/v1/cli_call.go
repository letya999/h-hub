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

type CLIInput struct {
	Args     json.RawMessage
	Envelope string
}

// CallCLI runs a worker command using its reviewed argument schema.
func CallCLI(ctx context.Context, slot int, token, key string, input CLIInput) (json.RawMessage, error) {
	var slots map[string]json.RawMessage
	if err := json.Unmarshal(input.Args, &slots); err != nil || slots == nil {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	peer := NewHTTPClient(SocketPath(slot), token, time.Minute)
	var result json.RawMessage
	if err := peer.DoLimit(ctx, httpapi.Call{Method: http.MethodPost, Path: ExecPath, Key: key,
		Req: slots, Resp: &result, Limit: 2*(64<<10)*6 + 1024, Header: http.Header{WorkerCredentialHeader: {input.Envelope}}}); err != nil {
		return nil, fmt.Errorf("invoke local CLI worker: %w", err)
	}
	return result, nil
}

// ProbeCLI requires the reviewed command to exit successfully.
func ProbeCLI(ctx context.Context, slot int, token, key string) error {
	raw, err := CallCLI(ctx, slot, token, key, CLIInput{Args: json.RawMessage(`{}`)})
	if err != nil {
		return err
	}
	var result ExecResp
	if json.Unmarshal(raw, &result) != nil || result.Status != "exited" || result.ExitCode != 0 || result.TimedOut {
		return fmt.Errorf("CLI connector probe did not exit successfully")
	}
	return nil
}
