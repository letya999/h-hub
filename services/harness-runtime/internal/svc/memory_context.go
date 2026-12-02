package svc

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/locale"
)

type memorySelection struct {
	refs        []string
	unavailable bool
}

func pinMemory(ctx context.Context, s *Server, a *Admission, tools map[string]string, input string) memorySelection {
	if tools["memory_search"] != "memory" {
		return memorySelection{}
	}
	if len(input) > mv1.RecallBudget {
		input = strings.ToValidUTF8(input[:mv1.RecallBudget], "")
	}
	if strings.TrimSpace(input) == "" {
		return memorySelection{}
	}
	res, err := fetchMemory(ctx, s, a, thv1.MemoryContextReq{Query: input})
	if err != nil {
		noteMemoryUnavailable(s, ctx, err)
		return memorySelection{unavailable: true}
	}
	return memorySelection{refs: res.References()}
}

func noteMemoryUnavailable(s *Server, ctx context.Context, err error) {
	if s.deps.Log != nil {
		s.deps.Log.Info(ctx, "memory context unavailable", "code", herrors.CodeOf(err))
	}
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
	unavailable := a.memoryPlan.unavailable
	lookup := func(refs []string) mv1.RecallResp {
		if !offered || len(refs) == 0 {
			return mv1.RecallResp{}
		}
		res, err := fetchMemory(ctx, s, a, thv1.MemoryContextReq{Refs: refs})
		if err != nil {
			noteMemoryUnavailable(s, ctx, err)
			unavailable = true
			return mv1.RecallResp{}
		}
		return res
	}
	cut := memoryTurnStart(messages)
	pinned, err := hydrateMemoryHistory(messages, cut, a.memoryPlan.refs, lookup)
	if err != nil {
		return "", err
	}
	if offered && cut < len(messages) {
		messages, err = insertMemoryEvidence(messages, cut+1, pinned, unavailable, a.language)
		if err != nil {
			return "", err
		}
	}
	return writeMemoryContext(req, messages, offered, a.language)
}

func hydrateMemoryHistory(messages []map[string]json.RawMessage, cut int, refs []string, lookup func([]string) mv1.RecallResp) (string, error) {
	budget, err := hydrateMemoryLinks(messages[cut:], lookup, mv1.RecallBudget)
	if err != nil {
		return "", err
	}
	pinned, err := memoryContent(lookup(refs), budget)
	if err != nil {
		return "", err
	}
	if pinned != emptyMemory {
		budget -= len(pinned)
	}
	if _, err := hydrateMemoryLinks(messages[:cut], lookup, budget); err != nil {
		return "", err
	}
	return pinned, nil
}

func writeMemoryContext(req map[string]json.RawMessage, messages []map[string]json.RawMessage, offered bool, lang locale.Lang) (string, error) {
	encoded, err := json.Marshal(messages)
	if err != nil {
		return "", fmt.Errorf("encode hydrated memory: %w", err)
	}
	req["messages"] = encoded
	if !offered {
		return "", nil
	}
	return "\n\n" + locale.T(lang, "tool.memory.guidance"), nil
}

func memoryTurnStart(messages []map[string]json.RawMessage) int {
	for i, msg := range slices.Backward(messages) {
		if string(msg["role"]) == `"user"` {
			return i
		}
	}
	return len(messages)
}

func hydrateMemoryLinks(messages []map[string]json.RawMessage, lookup func([]string) mv1.RecallResp, budget int) (int, error) {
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
		var err error
		budget, err = replaceMemoryToolResult(msg, lookup(refs), budget)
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
	if body == emptyMemory {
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

const emptyMemory = `{"results":[]}`

func memoryContent(res mv1.RecallResp, budget int) (string, error) {
	if len(res.Results) == 0 {
		return emptyMemory, nil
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
	return emptyMemory, nil
}

func insertMemoryEvidence(messages []map[string]json.RawMessage, at int, data string, unavailable bool, lang locale.Lang) ([]map[string]json.RawMessage, error) {
	if data == emptyMemory && !unavailable {
		return messages, nil
	}
	title := locale.T(lang, "tool.memory.evidence")
	if unavailable {
		title = locale.T(lang, "tool.memory.unavailable")
	}
	content, err := json.Marshal(title + "\n" + data)
	if err != nil {
		return nil, fmt.Errorf("encode memory evidence: %w", err)
	}
	// A provider tool result has a matching assistant call and carries no user authority.
	id := fmt.Sprintf("%q", "memory-"+rand.Text())
	call := map[string]json.RawMessage{
		"role": json.RawMessage(`"assistant"`), "tool_calls": json.RawMessage(`[{"id":` + id + `,"type":"function","function":{"name":"hhub_memory_context","arguments":"{}"}}]`),
	}
	result := map[string]json.RawMessage{"role": json.RawMessage(`"tool"`), "tool_call_id": json.RawMessage(id), "content": content}
	return slices.Insert(messages, at, call, result), nil
}
