package svc

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/locale"
)

type memorySelection struct {
	ready       bool
	unavailable bool
}

var citedPath = regexp.MustCompile("`([a-z0-9-]+(?:/[a-z0-9-]+)?\\.md)`")

func recordMemoryCitations(ctx context.Context, s *Server, a *Admission, answer string) {
	if !a.memoryPlan.ready {
		return
	}
	var paths []string
	for _, match := range citedPath.FindAllStringSubmatch(answer, mv1.MaxResults) {
		paths = append(paths, match[1])
	}
	if len(paths) > 0 {
		bounded, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if _, err := fetchMemory(bounded, s, a, thv1.MemoryContextReq{Project: true, Citations: paths}); err != nil {
			noteMemoryUnavailable(s, bounded, err)
		}
	}
}

func pinMemory(ctx context.Context, s *Server, a *Admission, tools map[string]string, input string) memorySelection {
	if tools["memory_search"] != "memory" {
		return memorySelection{}
	}
	input = strings.ToValidUTF8(input[:min(len(input), mv1.RecallBudget)], " ")
	if input == "" {
		input = " "
	}
	_, err := fetchMemory(ctx, s, a, thv1.MemoryContextReq{Query: input, Project: true})
	if err != nil {
		noteMemoryUnavailable(s, ctx, err)
		return memorySelection{unavailable: true}
	}
	return memorySelection{ready: true}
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
	lookup := func(query thv1.MemoryContextReq) mv1.RecallResp {
		if !offered {
			return mv1.RecallResp{}
		}
		res, err := fetchMemory(ctx, s, a, query)
		if err != nil {
			noteMemoryUnavailable(s, ctx, err)
			unavailable = true
			return mv1.RecallResp{}
		}
		return res
	}
	cut := memoryTurnStart(messages)
	var contextData mv1.RecallResp
	if a.memoryPlan.ready {
		contextData = lookup(thv1.MemoryContextReq{Project: true})
	}
	pinned, err := hydrateMemoryHistory(messages, cut, contextData, lookup)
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

func hydrateMemoryHistory(messages []map[string]json.RawMessage, cut int, res mv1.RecallResp, lookup func(thv1.MemoryContextReq) mv1.RecallResp) (string, error) {
	budget, err := hydrateMemoryLinks(messages[cut:], lookup, mv1.RecallBudget)
	if err != nil {
		return "", err
	}
	pinned, err := memoryContent(res, budget+mv1.DocumentBudget)
	if err != nil {
		return "", err
	}
	budget = max(0, budget-len(pinned))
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

func hydrateMemoryLinks(messages []map[string]json.RawMessage, lookup func(thv1.MemoryContextReq) mv1.RecallResp, budget int) (int, error) {
	remaining := mv1.MaxResults
	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]
		link, ok := memoryLink(msg)
		if !ok {
			continue
		}
		var res mv1.RecallResp
		if remaining > 0 && budget > 32 {
			remaining--
			res = lookup(link)
		}
		var err error
		budget, err = replaceMemoryToolResult(msg, res, budget)
		if err != nil {
			return 0, err
		}
	}
	return budget, nil
}

func replaceMemoryToolResult(msg map[string]json.RawMessage, res mv1.RecallResp, budget int) (int, error) {
	limit := budget
	if res.View != nil {
		limit = mv1.DocumentBudget
	}
	body, err := memoryContent(res, limit)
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
	return max(0, budget-len(body)), nil
}

func memoryLink(msg map[string]json.RawMessage) (thv1.MemoryContextReq, bool) {
	var empty thv1.MemoryContextReq
	var text string
	var link struct {
		Refs *[]string `json:"memory_refs"`
		Path string    `json:"memory_path"`
	}
	if string(msg["role"]) != `"tool"` || json.Unmarshal(msg["content"], &text) != nil || json.Unmarshal([]byte(text), &link) != nil {
		return empty, false
	}
	if link.Refs != nil {
		return thv1.MemoryContextReq{Refs: *link.Refs}, true
	}
	return thv1.MemoryContextReq{Path: link.Path}, link.Path != ""
}

const emptyMemory = `{"results":[]}`

func memoryContent(res mv1.RecallResp, budget int) (string, error) {
	if res.Results == nil {
		res.Results = []mv1.Evidence{}
	}
	for {
		raw, err := json.Marshal(res)
		if err != nil {
			return "", fmt.Errorf("encode evidence: %w", err)
		}
		if len(raw) <= budget {
			return string(raw), nil
		}
		if len(res.Results) == 0 {
			return emptyMemory, nil
		}
		res.Results = res.Results[:len(res.Results)-1]
	}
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
