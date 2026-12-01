package svc

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/locale"
)

func pinMemory(ctx context.Context, s *Server, a *Admission, tools map[string]string, input string) ([]string, error) {
	if tools["memory_search"] != "memory" {
		return nil, nil
	}
	if len(input) > mv1.RecallBudget {
		input = strings.ToValidUTF8(input[:mv1.RecallBudget], "")
	}
	if strings.TrimSpace(input) == "" {
		return nil, nil
	}
	res, err := fetchMemory(ctx, s, a, thv1.MemoryContextReq{Query: input})
	if err != nil {
		return nil, err
	}
	return res.References(), nil
}

func fetchMemory(ctx context.Context, s *Server, a *Admission, req thv1.MemoryContextReq) (mv1.RecallResp, error) {
	req.Run, req.Digest = a.Run, a.Digest
	res, err := toolClient(s, a).MemoryContext(ctx, req)
	if err == nil {
		return res, nil
	}
	switch herrors.CodeOf(err) {
	case herrors.CodeForbidden, herrors.CodeStale, herrors.CodeNotFound:
		return mv1.RecallResp{Results: []mv1.Evidence{}}, nil
	default:
		return res, fmt.Errorf("load approved memory: %w", err)
	}
}

func hydrateMemory(s *Server, ctx context.Context, a *Admission, req map[string]json.RawMessage, offered bool) (string, error) {
	var messages []map[string]json.RawMessage
	if err := json.Unmarshal(req["messages"], &messages); err != nil {
		return "", fmt.Errorf("decode memory history: %w", err)
	}
	lookup := func(refs []string) (mv1.RecallResp, error) {
		if !offered || len(refs) == 0 {
			return mv1.RecallResp{Results: []mv1.Evidence{}}, nil
		}
		return fetchMemory(ctx, s, a, thv1.MemoryContextReq{Refs: refs})
	}
	cut := memoryTurnStart(messages)
	budget, err := hydrateMemoryLinks(messages[cut:], lookup, mv1.RecallBudget)
	if err != nil {
		return "", err
	}
	budget, err = injectPinnedMemory(messages, lookup, a.memoryRefs, budget, a.language)
	if err != nil {
		return "", err
	}
	if _, err := hydrateMemoryLinks(messages[:cut], lookup, budget); err != nil {
		return "", err
	}
	encoded, err := json.Marshal(messages)
	if err != nil {
		return "", fmt.Errorf("encode hydrated memory: %w", err)
	}
	req["messages"] = encoded
	if !offered {
		return "", nil
	}
	return "\n\n" + locale.T(a.language, "tool.memory.guidance"), nil
}

func injectPinnedMemory(messages []map[string]json.RawMessage, lookup func([]string) (mv1.RecallResp, error), refs []string, budget int, lang locale.Lang) (int, error) {
	res, err := lookup(refs)
	if err != nil {
		return 0, err
	}
	text, err := memoryContent(res, budget)
	if err != nil || text == `{"results":[]}` {
		return budget, err
	}
	if err := attachEvidence(messages, locale.T(lang, "tool.memory.evidence")+"\n"+text); err != nil {
		return 0, err
	}
	return budget - len(text), nil
}

func memoryTurnStart(messages []map[string]json.RawMessage) int {
	for i, msg := range slices.Backward(messages) {
		if string(msg["role"]) == `"user"` {
			return i
		}
	}
	return len(messages)
}

func hydrateMemoryLinks(messages []map[string]json.RawMessage, lookup func([]string) (mv1.RecallResp, error), budget int) (int, error) {
	remaining := mv1.MaxResults
	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]
		refs, ok := memoryLink(msg)
		if !ok {
			continue
		}
		if remaining > 0 && budget > 32 && len(refs) <= mv1.MaxResults {
			remaining--
		} else {
			refs = nil
		}
		res, err := lookup(refs)
		if err != nil {
			return 0, err
		}
		budget, err = replaceMemoryToolResult(msg, res, budget)
		if err != nil {
			return 0, err
		}
	}
	return budget, nil
}

func replaceMemoryToolResult(msg map[string]json.RawMessage, res mv1.RecallResp, budget int) (int, error) {
	body, err := memoryContent(res, budget)
	if err != nil {
		return 0, err
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return 0, fmt.Errorf("encode recalled tool result: %w", err)
	}
	msg["content"] = encoded
	if body == `{"results":[]}` {
		return budget, nil
	}
	return budget - len(body), nil
}

func memoryLink(msg map[string]json.RawMessage) ([]string, bool) {
	var text string
	var link struct {
		Refs *[]string `json:"memory_refs"`
	}
	if string(msg["role"]) != `"tool"` || json.Unmarshal(msg["content"], &text) != nil || json.Unmarshal([]byte(text), &link) != nil || link.Refs == nil {
		return nil, false
	}
	return *link.Refs, true
}

func memoryContent(res mv1.RecallResp, budget int) (string, error) {
	if len(res.Results) == 0 {
		return `{"results":[]}`, nil
	}
	for len(res.Results) > 0 {
		raw, err := json.Marshal(res)
		if err != nil {
			return "", fmt.Errorf("encode evidence: %w", err)
		}
		if len(raw) <= budget {
			return string(raw), nil
		}
		res.Results = res.Results[:len(res.Results)-1]
	}
	return `{"results":[]}`, nil
}

func attachEvidence(messages []map[string]json.RawMessage, evidence string) error {
	for i := len(messages) - 1; i >= 0; i-- {
		if string(messages[i]["role"]) != `"user"` {
			continue
		}
		raw, err := appendEvidence(messages[i]["content"], evidence)
		if err != nil {
			return err
		}
		messages[i]["content"] = raw
		return nil
	}
	return nil
}

func appendEvidence(raw json.RawMessage, evidence string) (json.RawMessage, error) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		body, err := json.Marshal(text + "\n\n" + evidence)
		if err != nil {
			return nil, fmt.Errorf("encode evidence context: %w", err)
		}
		return body, nil
	}
	var parts []json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return nil, fmt.Errorf("decode evidence context: %w", err)
	}
	part, err := json.Marshal(map[string]string{"type": "text", "text": evidence})
	if err != nil {
		return nil, fmt.Errorf("encode evidence part: %w", err)
	}
	body, err := json.Marshal(append(parts, part))
	if err != nil {
		return nil, fmt.Errorf("encode evidence parts: %w", err)
	}
	return body, nil
}
