package svc

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	mv1 "github.com/letya999/h-hub/contracts/model/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/locale"
)

func completeModel(ctx context.Context, c *mv1.Client, req mv1.CompleteReq, offered map[string]bool, projected []thv1.ToolInfo) (json.RawMessage, error) {
	first, acted, err := checkedCompletion(ctx, c, req, offered)
	if acted || err != nil {
		return first, err
	}
	reply := modelReply(first)
	missing := connectorToolDenial(reply, offered, projected)
	check := offered["connectors_list"] && connectorCheckPromise(reply)
	retry, err := connectorRetryRequest(req.Request, offered, projected, missing, check)
	if err != nil || len(retry) == 0 {
		return first, err
	}
	req.Request = retry
	answer, acted, err := checkedCompletion(ctx, c, req, offered)
	if acted || err != nil {
		return answer, err
	}
	if unresolvedConnectorReply(modelReply(answer), offered, projected, missing, check) {
		return connectorCheckNotice(answer)
	}
	return answer, nil
}

func connectorRetryRequest(raw json.RawMessage, offered map[string]bool, projected []thv1.ToolInfo, missing, check bool) (json.RawMessage, error) {
	retry, err := catalogRetry(raw, offered, projected, missing)
	if err != nil || !check {
		return retry, err
	}
	if len(retry) == 0 {
		retry = raw
	}
	return retryConnectorCheck(retry)
}

func unresolvedConnectorReply(reply string, offered map[string]bool, projected []thv1.ToolInfo, missing, check bool) bool {
	return check && connectorCheckPromise(reply) || missing && connectorToolDenial(reply, offered, projected)
}

func connectorToolDenial(reply string, offered map[string]bool, projected []thv1.ToolInfo) bool {
	reply = strings.ToLower(reply)
	if !slices.ContainsFunc([]string{"нет", "недоступ", "не доступ", "not available", "unavailable", "no access", "don't have access"},
		func(marker string) bool { return strings.Contains(reply, marker) }) {
		return false
	}
	return slices.ContainsFunc(projected, func(tool thv1.ToolInfo) bool {
		if !connectorTool(tool) || !offered[tool.Name] {
			return false
		}
		_, name, ok := strings.Cut(strings.TrimPrefix(tool.Name, "conn_"), "_")
		return ok && strings.Contains(reply, strings.ToLower(name))
	})
}

func modelReply(raw json.RawMessage) string {
	var response struct {
		Choices []struct {
			Message struct {
				Content   string
				ToolCalls []json.RawMessage `json:"tool_calls"`
			}
		}
	}
	if json.Unmarshal(raw, &response) != nil || len(response.Choices) != 1 || len(response.Choices[0].Message.ToolCalls) != 0 {
		return ""
	}
	return response.Choices[0].Message.Content
}

func connectorCheckPromise(reply string) bool {
	reply = strings.ToLower(strings.TrimSpace(reply))
	if len(reply) > 420 || strings.Contains(reply, "\n") || !strings.Contains(reply, "коннектор") && !strings.Contains(reply, "connector") {
		return false
	}
	return slices.ContainsFunc([]string{"сейчас проверю", "проверю", "i'll check", "i will check", "let me check"},
		func(prefix string) bool { return strings.HasPrefix(reply, prefix+" ") })
}

func retryConnectorCheck(raw json.RawMessage) (json.RawMessage, error) {
	var request map[string]json.RawMessage
	if err := json.Unmarshal(raw, &request); err != nil {
		return nil, fmt.Errorf("read connector check request: %w", err)
	}
	var messages []map[string]json.RawMessage
	if err := json.Unmarshal(request["messages"], &messages); err != nil || len(messages) == 0 {
		return nil, fmt.Errorf("connector check requires a system message")
	}
	const guidance = "\n\nFinish the connector check in this turn. For connection status call connectors_list. " +
		"For available connector tools report their exact names from the current tool list. " +
		"When none are offered, state that directly. Report a result or a reason you cannot verify it before ending the turn."
	if err := appendSystemGuidance(messages[0], guidance); err != nil {
		return nil, err
	}
	var err error
	request["messages"], err = json.Marshal(messages)
	if err != nil {
		return nil, fmt.Errorf("encode connector check messages: %w", err)
	}
	return json.Marshal(request) //nolint:wrapcheck // caller labels the model gateway failure
}

func connectorCheckNotice(raw json.RawMessage) (json.RawMessage, error) {
	var response map[string]json.RawMessage
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, fmt.Errorf("read incomplete connector check: %w", err)
	}
	var choices []map[string]json.RawMessage
	if err := json.Unmarshal(response["choices"], &choices); err != nil || len(choices) != 1 {
		return nil, fmt.Errorf("read incomplete connector choice")
	}
	var message map[string]json.RawMessage
	if err := json.Unmarshal(choices[0]["message"], &message); err != nil {
		return nil, fmt.Errorf("read incomplete connector message: %w", err)
	}
	notice := locale.T(locale.FromText(modelReply(raw), locale.EN), "model.connector-check-incomplete")
	var err error
	message["content"], err = json.Marshal(notice)
	if err != nil {
		return nil, fmt.Errorf("encode connector check notice: %w", err)
	}
	choices[0]["message"], err = json.Marshal(message)
	if err != nil {
		return nil, fmt.Errorf("encode connector check message: %w", err)
	}
	response["choices"], err = json.Marshal(choices)
	if err != nil {
		return nil, fmt.Errorf("encode connector check choice: %w", err)
	}
	return json.Marshal(response) //nolint:wrapcheck // caller labels the model gateway failure
}

func checkedCompletion(ctx context.Context, c *mv1.Client, req mv1.CompleteReq, offered map[string]bool) (json.RawMessage, bool, error) {
	res, err := c.Complete(ctx, req)
	if err != nil {
		return nil, false, fmt.Errorf("complete admitted turn: %w", err)
	}
	acted, err := checkReturnedTools(res.Response, offered)
	return res.Response, acted, err
}

func catalogRetry(body json.RawMessage, offered map[string]bool, projected []thv1.ToolInfo, missing bool) (json.RawMessage, error) {
	if !missing && !slices.ContainsFunc(projected, func(t thv1.ToolInfo) bool {
		return offersCatalog(t, offered)
	}) {
		return nil, nil
	}
	var request map[string]json.RawMessage
	if err := json.Unmarshal(body, &request); err != nil {
		return nil, fmt.Errorf("read model request for catalog check: %w", err)
	}
	messages, err := catalogRetryMessages(request["messages"], offered, projected, missing)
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

func catalogRetryMessages(raw json.RawMessage, offered map[string]bool, projected []thv1.ToolInfo, missing bool) (json.RawMessage, error) {
	var messages []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &messages); err != nil {
		return nil, fmt.Errorf("read the admitted conversation for catalog check: %w", err)
	}
	if len(messages) < 2 {
		return nil, fmt.Errorf("catalog check requires an admitted conversation")
	}
	last := messages[len(messages)-1]
	if string(last["role"]) != `"user"` || !missing && !hasCatalogReference(string(last["content"]), offered, projected) {
		return nil, nil
	}
	if err := appendSystemGuidance(messages[0], catalogGuidance(missing)); err != nil {
		return nil, err
	}
	messages = slices.DeleteFunc(messages, func(m map[string]json.RawMessage) bool {
		return staleCatalogReply(m, offered, projected)
	})
	retry, err := json.Marshal(messages)
	if err != nil {
		return nil, fmt.Errorf("encode admitted conversation for catalog check: %w", err)
	}
	return retry, nil
}

func appendSystemGuidance(message map[string]json.RawMessage, guidance string) error {
	var prompt string
	if err := json.Unmarshal(message["content"], &prompt); err != nil {
		return fmt.Errorf("read admitted system prompt: %w", err)
	}
	raw, err := json.Marshal(prompt + guidance)
	if err != nil {
		return fmt.Errorf("encode admitted system prompt: %w", err)
	}
	message["content"] = raw
	return nil
}

func catalogGuidance(missing bool) string {
	// A text reply or generic question has not performed the action.
	guidance := "\n\nRecheck the latest request against the live tool catalog. No action has been taken for this message. " +
		"For an explicit connection request, emit the native tool call before replying. " +
		"The connection tool itself requests confirmation when both arguments are known. " +
		"Use its result before claiming that confirmation was requested or that an entry is missing. " +
		"If the user only asked a question, answer it."
	if missing {
		guidance += " The preceding reply claimed a tool in the current list was unavailable. " +
			"Use the current tool definitions and call the relevant listed connector when needed to answer the user."
	}
	return guidance
}

func staleCatalogReply(message map[string]json.RawMessage, offered map[string]bool, projected []thv1.ToolInfo) bool {
	if string(message["role"]) != `"assistant"` || len(message["tool_calls"]) != 0 {
		return false
	}
	reply := string(message["content"])
	return hasCatalogReference(reply, offered, projected) || connectorToolDenial(reply, offered, projected)
}

func hasCatalogReference(input string, offered map[string]bool, projected []thv1.ToolInfo) bool {
	return slices.ContainsFunc(projected, func(tool thv1.ToolInfo) bool {
		return offersCatalog(tool, offered) && refersToConnector(tool, input)
	})
}

func refersToConnector(tool thv1.ToolInfo, input string) bool {
	if tool.Name == "connectors_begin" && strings.Contains(input, "https://") {
		return true
	}
	return slices.ContainsFunc(tool.CatalogReferences, func(ref string) bool { return strings.Contains(input, ref) })
}

func offersCatalog(tool thv1.ToolInfo, offered map[string]bool) bool {
	return offered[tool.Name] && (tool.Name == "connectors_begin" || len(tool.CatalogReferences) > 0)
}
