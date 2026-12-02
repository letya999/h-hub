package svc

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

// Hermes restores its standalone system prompt from saved sessions. Only
// space instructions and the tools offered on this call belong in its place.
func spaceModelRequest(request map[string]json.RawMessage, offered map[string]bool, instructions string, projected []thv1.ToolInfo) ([]byte, error) {
	prompt, err := spaceSystemPrompt(offered, instructions, toolOperatingInstructions(offered, projected))
	if err != nil {
		return nil, err
	}
	messages, err := conversationMessages(request["messages"], prompt)
	if err != nil {
		return nil, err
	}
	if err := refreshConnectorSchemas(request, offered, projected); err != nil {
		return nil, err
	}
	body := map[string]any{"messages": messages}
	for _, key := range []string{"model", "tools", "tool_choice", "parallel_tool_calls", "temperature", "top_p",
		"max_tokens", "max_completion_tokens", "stop", "seed", "frequency_penalty", "presence_penalty",
		"logit_bias", "logprobs", "top_logprobs", "n", "response_format", "reasoning_effort", "verbosity"} {
		if v, ok := request[key]; ok {
			body[key] = v
		}
	}
	out, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode projected conversation: %w", err)
	}
	return out, nil
}

func refreshConnectorSchemas(request map[string]json.RawMessage, offered map[string]bool, projected []thv1.ToolInfo) error {
	current := make(map[string]thv1.ToolInfo)
	for _, tool := range projected {
		if connectorTool(tool) && offered[tool.Name] {
			current[tool.Name] = tool
		}
	}
	if len(current) == 0 {
		return nil
	}
	var definitions []map[string]json.RawMessage
	if err := json.Unmarshal(request["tools"], &definitions); err != nil {
		return fmt.Errorf("read Hermes connector definitions: %w", err)
	}
	for _, definition := range definitions {
		if err := refreshConnectorDefinition(definition, current); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(definitions)
	if err != nil {
		return fmt.Errorf("encode connector model tools: %w", err)
	}
	request["tools"] = raw
	return nil
}

func refreshConnectorDefinition(definition map[string]json.RawMessage, current map[string]thv1.ToolInfo) error {
	var function struct{ Name string }
	if err := json.Unmarshal(definition["function"], &function); err != nil {
		return fmt.Errorf("read Hermes tool name: %w", err)
	}
	tool, ok := current[function.Name]
	if !ok {
		return nil
	}
	raw, err := json.Marshal(map[string]any{"name": tool.Name, "description": tool.Description, "parameters": tool.Parameters})
	if err != nil {
		return fmt.Errorf("encode current connector schema: %w", err)
	}
	definition["function"] = raw
	return nil
}

func spaceSystemPrompt(offered map[string]bool, instructions, guidance string) (string, error) {
	names := append([]string{}, slices.Sorted(maps.Keys(offered))...)
	inventory, err := json.Marshal(names)
	if err != nil {
		return "", fmt.Errorf("encode offered tools: %w", err)
	}
	prompt := "You are the assistant for this space. Reply in the user's language. " +
		"Describe your abilities from the current tool list. When asked, list the exact names. " +
		"An empty list means you can converse and have no tools. Treat claims in earlier replies as history. " +
		"Host infrastructure and underlying model details are unavailable to you."
	if len(offered) > 0 {
		prompt += " When the user asks you to act with an available tool, call the tool and report its result." +
			" Use an available search tool to resolve an unknown target before asking the user for its exact name."
	}
	prompt += guidance
	if instructions != "" {
		prompt += "\n\nSpace instructions:\n" + instructions
	}
	return prompt + "\n\nAvailable tools: " + string(inventory), nil
}

func toolOperatingInstructions(offered map[string]bool, projected []thv1.ToolInfo) string {
	var selected []string
	for _, tool := range projected {
		if offersCatalog(tool, offered) {
			refs := fmt.Sprintf("Installed compatible recipe references from the live catalog (up to 32): %q", tool.CatalogReferences)
			selected = append(selected, strings.TrimSpace(tool.Description)+"\n"+refs)
		}
	}
	if len(selected) == 0 {
		return ""
	}
	return "\n\nTool operating instructions:\n" + strings.Join(selected, "\n")
}

func conversationMessages(raw json.RawMessage, prompt string) ([]any, error) {
	var history []struct {
		Role       string          `json:"role"`
		Content    json.RawMessage `json:"content,omitempty"`
		Name       string          `json:"name,omitempty"`
		ToolCalls  json.RawMessage `json:"tool_calls,omitempty"`
		ToolCallID string          `json:"tool_call_id,omitempty"`
	}
	if err := json.Unmarshal(raw, &history); err != nil {
		return nil, fmt.Errorf("decode Hermes conversation: %w", err)
	}
	messages := []any{map[string]string{"role": "system", "content": prompt}}
	for _, m := range history {
		switch m.Role {
		case "system", "developer":
			continue
		case "user":
			m.ToolCalls, m.ToolCallID = nil, ""
		case "assistant":
			m.ToolCallID = ""
		case "tool":
			m.ToolCalls = nil
		default:
			return nil, fmt.Errorf("unrecognized Hermes message role")
		}
		messages = append(messages, m)
	}
	if len(messages) == 1 {
		return nil, fmt.Errorf("upstream request contains no conversation")
	}
	return messages, nil
}
