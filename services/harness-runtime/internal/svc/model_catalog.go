package svc

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	mv1 "github.com/letya999/h-hub/contracts/model/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

func completeModel(ctx context.Context, c *mv1.Client, req mv1.CompleteReq, offered map[string]bool, projected []thv1.ToolInfo) (json.RawMessage, error) {
	first, acted, err := checkedCompletion(ctx, c, req, offered)
	if acted || err != nil {
		return first, err
	}
	retry, err := catalogRetry(req.Request, offered, projected)
	if err != nil || len(retry) == 0 {
		return first, err
	}
	req.Request = retry
	answer, _, err := checkedCompletion(ctx, c, req, offered)
	return answer, err
}

func checkedCompletion(ctx context.Context, c *mv1.Client, req mv1.CompleteReq, offered map[string]bool) (json.RawMessage, bool, error) {
	res, err := c.Complete(ctx, req)
	if err != nil {
		return nil, false, fmt.Errorf("complete admitted turn: %w", err)
	}
	acted, err := checkReturnedTools(res.Response, offered)
	return res.Response, acted, err
}

func catalogRetry(body json.RawMessage, offered map[string]bool, projected []thv1.ToolInfo) (json.RawMessage, error) {
	if !slices.ContainsFunc(projected, func(t thv1.ToolInfo) bool {
		return offersCatalog(t, offered)
	}) {
		return nil, nil
	}
	var request map[string]json.RawMessage
	if err := json.Unmarshal(body, &request); err != nil {
		return nil, fmt.Errorf("read model request for catalog check: %w", err)
	}
	messages, err := catalogRetryMessages(request["messages"], offered, projected)
	if err != nil || len(messages) == 0 {
		return nil, err
	}
	request["messages"] = messages
	retry, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("encode catalog check request: %w", err)
	}
	return retry, nil
}

func catalogRetryMessages(raw json.RawMessage, offered map[string]bool, projected []thv1.ToolInfo) (json.RawMessage, error) {
	var messages []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &messages); err != nil {
		return nil, fmt.Errorf("read the admitted conversation for catalog check: %w", err)
	}
	if len(messages) < 2 {
		return nil, fmt.Errorf("catalog check requires an admitted conversation")
	}
	last := messages[len(messages)-1]
	if string(last["role"]) != `"user"` || !hasCatalogReference(string(last["content"]), offered, projected) {
		return nil, nil
	}
	var prompt string
	if err := json.Unmarshal(messages[0]["content"], &prompt); err != nil {
		return nil, fmt.Errorf("read the admitted system prompt for catalog check: %w", err)
	}
	// A text reply or a generic question has not performed the action. Recheck without
	// passing that answer back as evidence or issuing an application-side call.
	prompt += "\n\nRecheck the latest request against the live tool catalog. No action has been taken for this message. " +
		"For an explicit connection request, emit the native tool call before replying. " +
		"The connection tool itself requests confirmation when both arguments are known. " +
		"Use its result before claiming that confirmation was requested or that an entry is missing. " +
		"If the user only asked a question, answer it."
	prologue, err := json.Marshal(prompt)
	if err != nil {
		return nil, fmt.Errorf("encode model prompt for catalog check: %w", err)
	}
	messages[0]["content"] = prologue
	messages = slices.DeleteFunc(messages, func(m map[string]json.RawMessage) bool {
		return catalogGuess(m, offered, projected)
	})
	retry, err := json.Marshal(messages)
	if err != nil {
		return nil, fmt.Errorf("encode admitted conversation for catalog check: %w", err)
	}
	return retry, nil
}

func catalogGuess(message map[string]json.RawMessage, offered map[string]bool, projected []thv1.ToolInfo) bool {
	return string(message["role"]) == `"assistant"` && len(message["tool_calls"]) == 0 &&
		hasCatalogReference(string(message["content"]), offered, projected)
}

func hasCatalogReference(input string, offered map[string]bool, projected []thv1.ToolInfo) bool {
	for _, tool := range projected {
		if offered[tool.Name] && slices.ContainsFunc(tool.CatalogReferences, func(ref string) bool { return strings.Contains(input, ref) }) {
			return true
		}
	}
	return false
}

func offersCatalog(tool thv1.ToolInfo, offered map[string]bool) bool {
	return offered[tool.Name] && len(tool.CatalogReferences) > 0
}
