package svc

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

// The reviewed recipe supplies the entire argv for this operation.
func callCLI(ctx context.Context, w sv1.ClaimWorkerResp, key string, args json.RawMessage) (json.RawMessage, error) {
	var slots map[string]json.RawMessage
	if err := json.Unmarshal(args, &slots); err != nil || slots == nil || len(slots) != 0 {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	peer := wv1.NewHTTPClient(wv1.SocketPath(w.SocketSlot), w.Token, time.Minute)
	var result json.RawMessage
	if err := peer.DoLimit(ctx, httpapi.Call{Method: http.MethodPost, Path: wv1.ExecPath, Key: key,
		Req: slots, Resp: &result, Limit: wv1.MaxBody}); err != nil {
		return nil, fmt.Errorf("invoke local CLI worker: %w", err)
	}
	return result, nil
}
