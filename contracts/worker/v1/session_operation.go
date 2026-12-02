package v1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

// SessionOperation translates a model terminal operation to the worker wire.
type SessionOperation struct {
	key  string
	path string
	req  any
	resp any
}

func (op SessionOperation) Forward(ctx context.Context, peer *httpapi.Client) (json.RawMessage, error) {
	if err := peer.DoLimit(ctx, httpapi.Call{Method: http.MethodPost, Path: op.path,
		Req: op.req, Resp: op.resp, Key: op.key, Limit: 300 << 10}); err != nil {
		return nil, fmt.Errorf("terminal session operation: %w", err)
	}
	raw, err := json.Marshal(op.resp)
	if err != nil {
		return nil, fmt.Errorf("encode terminal session result: %w", err)
	}
	return raw, nil
}

func (op SessionOperation) Session() string {
	switch req := op.req.(type) {
	case WriteReq:
		return req.Session
	case ReadReq:
		return req.Session
	case CloseReq:
		return req.Session
	}
	return ""
}

func (op SessionOperation) WithCursor(cursor uint64) SessionOperation {
	switch req := op.req.(type) {
	case WriteReq:
		if req.Since < cursor {
			req.Since = cursor
		}
		op.req = req
	case ReadReq:
		if !req.Spill && req.Since < cursor {
			req.Since = cursor
		}
		op.req = req
	}
	return op
}

func NewSessionOperation(key, endpoint string, arguments json.RawMessage) (SessionOperation, error) {
	op := SessionOperation{key: key}
	switch endpoint {
	case WritePath:
		var req WriteReq
		if err := json.Unmarshal(arguments, &req); err != nil {
			return op, fmt.Errorf("terminal write arguments: %w", err)
		}
		op.path, op.req, op.resp = WritePath, req, &SessionResp{}
	case ReadPath:
		var req ReadReq
		if err := json.Unmarshal(arguments, &req); err != nil {
			return op, fmt.Errorf("terminal read arguments: %w", err)
		}
		op.path, op.req, op.resp = ReadPath, req, &SessionResp{}
	case ClosePath:
		var req CloseReq
		if err := json.Unmarshal(arguments, &req); err != nil {
			return op, fmt.Errorf("terminal close arguments: %w", err)
		}
		op.path, op.req, op.resp = ClosePath, req, &SessionResp{}
	case ListPath:
		op.path, op.req, op.resp = ListPath, struct{}{}, &ListResp{}
	default:
		return op, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return op, nil
}

func (op SessionOperation) IsList() bool  { return op.path == ListPath }
func (op SessionOperation) IsClose() bool { return op.path == ClosePath }
