package svc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/locale"
)

const connectorWriteAction = "connector-write/"
const connectorWritePromptBytes = 3200

type connectorWrite struct {
	Tool, Actual, Connector, Inventory, Passport, Key, Args string
}

func bindConnectorWrite(c toolCall, conn connectorRow, actual string) connectorWrite {
	return connectorWrite{Tool: c.name, Actual: actual, Connector: conn.id, Inventory: conn.inventory,
		Passport: c.specDigest, Key: c.key, Args: string(c.args)}
}

func requestConnectorWrite(ctx context.Context, s *Server, c toolCall) (thv1.InvokeResp, error) {
	conn, actual, err := activeProjectedConnector(ctx, s, c)
	if err != nil {
		return thv1.InvokeResp{}, err
	}
	call := bindConnectorWrite(c, conn, actual)
	prompt, err := connectorWritePrompt(call, locale.FromCode(c.language))
	if err != nil {
		return thv1.InvokeResp{}, err
	}
	data, err := json.Marshal(call)
	if err != nil {
		return thv1.InvokeResp{}, fmt.Errorf("encode connector write: %w", err)
	}
	identity := sha256.Sum256([]byte(c.claims.Run + "\x00" + c.key))
	result, err := ownerreq.ApproveHumanAction(s.oreq, ctx, c.claims, ownerreq.ActionProposal{
		Group: fmt.Sprintf("%s%x/", connectorWriteAction, identity), Key: string(data), Prompt: prompt, Durable: true,
	})
	if err != nil {
		return thv1.InvokeResp{}, fmt.Errorf("request connector write approval: %w", err)
	}
	raw, err := marshalJSON(toolResult{Request: result.Request, State: result.State, Deadline: result.Deadline, Durable: true}, nil)
	return thv1.InvokeResp{Result: raw, Receipt: c.receipt, OwnerApproval: err == nil}, err
}

func connectorWritePrompt(call connectorWrite, lang locale.Lang) (string, error) {
	var normalized bytes.Buffer
	if !validApprovalArguments(call.Args) || json.Compact(&normalized, []byte(call.Args)) != nil || normalized.Bytes()[0] != '{' {
		return "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	var visible strings.Builder
	for _, r := range normalized.String() {
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			if r <= '\uffff' {
				fmt.Fprintf(&visible, `\u%04x`, r)
			} else {
				fmt.Fprintf(&visible, `\U%08x`, r)
			}
		} else {
			visible.WriteRune(r)
		}
	}
	prompt := locale.T(lang, "tool.connector-write-approval", "tool", call.Actual, "args", visible.String())
	if len(prompt) > connectorWritePromptBytes {
		return "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return prompt, nil
}

func applyConnectorWrite(ctx context.Context, s *Server, action ownerreq.ApprovedAction, approved string) (string, error) {
	_, raw, found := strings.Cut(approved, "/")
	var saved connectorWrite
	if !found || action.Run == "" || json.Unmarshal([]byte(raw), &saved) != nil {
		return "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	claims := idv1.RunClaims{Owner: action.Owner, Space: action.Space, Run: action.Run, Job: action.Job, Digest: saved.Passport}
	decision, err := admitClaims(ctx, s, claims, "connectors", saved.Tool)
	if err != nil {
		return "", err
	}
	if !decision.allowed || decision.specDigest != saved.Passport {
		return "", herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	call := toolCall{admission: decision, name: saved.Tool, key: saved.Key, args: json.RawMessage(saved.Args)}
	conn, actual, err := activeProjectedConnector(ctx, s, call)
	if err != nil {
		return "", err
	}
	if bindConnectorWrite(call, conn, actual) != saved || projectedConnectorDef(call).ReadOnly {
		return "", herrors.ErrStale
	}
	result, err := runTool(ctx, s, call, true)
	if err != nil {
		_, _, replay := terminalResult(s.db, ctx, projectedConnectorReceipt(call, conn.id))
		if herrors.CodeOf(replay) == herrors.CodeUncertain {
			return "channel.connector-write-uncertain", nil
		}
		return "", err
	}
	return connectorWriteOutcome(result.Result)
}

func connectorWriteOutcome(raw json.RawMessage) (string, error) {
	var output struct {
		IsError  bool
		ExitCode int
	}
	if json.Unmarshal(raw, &output) != nil || output.IsError || output.ExitCode != 0 {
		return "", herrors.New(herrors.CodeInvalid, "tool.connector-error")
	}
	return "channel.phase.done", nil
}
