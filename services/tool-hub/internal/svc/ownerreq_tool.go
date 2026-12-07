package svc

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	orv1 "github.com/letya999/h-hub/contracts/ownerreq/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/secretscan"
)

// askArgs are the argument object of the ask and choose tools.
type askArgs struct {
	Question string   `json:"question"`
	Options  []string `json:"options"`
}

// toolResult is everything the model may see: identity and state —
// no links, no nonces, no channel internals.
type toolResult struct {
	Request  string `json:"request_id"`
	State    string `json:"state"`
	Deadline int64  `json:"deadline"`
	Durable  bool   `json:"durable,omitempty"`
}

func invokeOwnerRequest(ctx context.Context, s *Server, call toolCall) (json.RawMessage, error) {
	var a askArgs
	if err := json.Unmarshal(call.args, &a); err != nil {
		return nil, herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err)
	}
	req := orv1.CreateReq{Prompt: a.Question, Options: a.Options}
	switch call.name {
	case "ask":
		req.Kind = orv1.KindQuestion
	case "choose":
		req.Kind = orv1.KindChoice
	default:
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg").
			With("tool", call.name)
	}
	res, err := ownerreq.CreateRunRequest(s.oreq, ctx, call.claims, req)
	if err != nil {
		return nil, fmt.Errorf("owner request: %w", err)
	}
	return ownerRequestResult(res)
}

func ownerRequestResult(res orv1.CreateResp) (json.RawMessage, error) {
	return marshalJSON(toolResult{Request: res.Request, State: res.State, Deadline: res.Deadline}, nil)
}

// Connector removal always proposes its own human approval for the exact IDs.
var reviewedEffects = []string{"terminal_write", "terminal_close", "config_edit", "skills_manage", "connectors_begin", "connectors_edit"}

func runTainted(ctx context.Context, s *Server, c toolCall) (bool, error) {
	var tainted bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM memory_run_taint WHERE run=$1 OR ($2<>'' AND run='job:' || $2))`,
		c.claims.Run, c.claims.Job).Scan(&tainted); err != nil {
		return false, fmt.Errorf("read external result provenance: %w", err)
	}
	return tainted, nil
}

func validApprovalArguments(args string) bool {
	const maxArgumentBytes = 3000
	var decoded any
	return len(args) <= maxArgumentBytes && json.Unmarshal([]byte(args), &decoded) == nil &&
		!secretscan.Contains(fmt.Sprint(decoded)) && !secretscan.Contains(args)
}

func approveToolEffect(ctx context.Context, s *Server, c toolCall, proposal ownerreq.ActionProposal) (json.RawMessage, error) {
	tainted, err := runTainted(ctx, s, c)
	if err != nil || !tainted && proposal.Prompt == "" {
		return nil, err
	}
	args := string(c.args)
	var pending orv1.CreateResp
	if tainted {
		if !validApprovalArguments(args) {
			return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		key := sha256.Sum256([]byte(c.specDigest + "\x00" + c.ts.Name + "\x00" + c.name + "\x00" + args))
		pending, err = ownerreq.ApproveHumanAction(s.oreq, ctx, c.claims, ownerreq.ActionProposal{
			Key: fmt.Sprintf("after-external/%x", key), Prompt: locale.T(locale.FromCode(c.language), "tool.effect-after-external", "tool", c.name, "args", args),
		})
	} else {
		pending, err = ownerreq.ApproveAction(s.oreq, ctx, c.claims, proposal.Key, proposal.Prompt)
	}
	if err != nil {
		return nil, fmt.Errorf("tool effect approval: %w", err)
	}
	if pending.State == orv1.StatePending {
		return ownerRequestResult(pending)
	}
	return nil, nil
}
