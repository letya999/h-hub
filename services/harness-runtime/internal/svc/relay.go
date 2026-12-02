package svc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	mv1 "github.com/letya999/h-hub/contracts/model/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
)

// Bridge is served exclusively on loopback. Its callers supply only an upstream
// execution handle. The signed run token and all downstream identity come from SubmitRun.
func (s *Server) Bridge() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /tools", s.scoped(func(w http.ResponseWriter, _ *http.Request, a *Admission) error {
		httpapi.WriteJSON(w, a.allowed)
		return nil
	}))
	mux.HandleFunc("POST /tool", s.scoped(s.serveTool))
	mux.HandleFunc("POST /v1/chat/completions", s.scoped(s.serveModel))
	return mux
}

func (s *Server) scoped(call func(http.ResponseWriter, *http.Request, *Admission) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-HHub-Admission")
		if !s.deps.Gateway.Authentic(id, r.Header.Get("X-HHub-Proof")) {
			http.Error(w, "unbound admission", http.StatusForbidden)
			return
		}
		a := s.lookupExecution(r.Context(), id)
		if a == nil {
			http.Error(w, "unknown admission", http.StatusForbidden)
			return
		}
		if err := call(w, r, a); err != nil {
			if a.probe != nil {
				a.probeResult(err)
				http.Error(w, "inventory request finished", http.StatusForbidden)
				return
			}
			s.refuse(a, err)
			http.Error(w, "admitted request refused", http.StatusForbidden)
		}
	}
}

func (s *Server) refuse(a *Admission, err error) {
	var refusal *herrors.Error
	if errors.As(err, &refusal) {
		err = errors.New(refusal.Error())
	}
	s.mu.Lock()
	if a.fault == nil {
		a.fault = err
	}
	s.mu.Unlock()
	a.stop()
}

func (s *Server) lookupExecution(ctx context.Context, id string) *Admission {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for {
		s.mu.Lock()
		if a := s.probeAdmission; a != nil && a.native.Admission == id {
			s.mu.Unlock()
			return a
		}
		for _, a := range s.admit {
			if a.native.Admission == id && !a.done && a.ctx.Err() == nil {
				s.mu.Unlock()
				return a
			}
		}
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil
		case <-changed:
		}
	}
}

func (s *Server) serveModel(w http.ResponseWriter, r *http.Request, a *Admission) error {
	var request map[string]json.RawMessage
	if err := httpapi.Decode(r, &request); err != nil {
		return fmt.Errorf("decode Hermes model request: %w", err)
	}
	offered, err := modelTools(request["tools"], a.allowed)
	if err != nil {
		return err
	}
	if a.probe != nil {
		if len(offered) != len(a.allowed) {
			return fmt.Errorf("hermes tool list is missing a projected tool")
		}
		a.probeResult(nil)
		http.Error(w, "startup inventory complete", http.StatusForbidden)
		return nil
	}
	stream := string(request["stream"]) == "true"
	catalog, err := loadSkillPrompt(r.Context(), toolClient(s, a), a, a.allowed)
	if err != nil {
		return err
	}
	if err := resolveSkillHistory(s, r.Context(), a, request); err != nil {
		return err
	}
	memoryGuide, err := hydrateMemory(s, r.Context(), a, request, offered["memory_search"])
	if err != nil {
		return err
	}
	body, err := spaceModelRequest(request, offered, s.deps.Rendered.Instructions+"\n\n"+catalog+memoryGuide, a.projected)
	if err != nil {
		return fmt.Errorf("encode Hermes model request: %w", err)
	}
	c := &mv1.Client{T: mv1.HTTP{C: httpapi.NewClientTimeout(s.deps.Rendered.ModelURL, a.Token,
		time.Duration(s.deps.Rendered.TimeoutMS)*time.Millisecond)}}
	res, err := completeModel(a.ctx, c, mv1.CompleteReq{Run: a.Run, Request: body}, offered, a.projected)
	if err != nil {
		return fmt.Errorf("model gateway: %w", err)
	}
	return writeCompletion(w, res, stream)
}

// A child may offer fewer tools than its parent. Each response is bound to its own request.
func modelTools(raw json.RawMessage, allowed map[string]string) (map[string]bool, error) {
	var definitions []struct{ Function struct{ Name string } }
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &definitions); err != nil {
			return nil, fmt.Errorf("decode Hermes tool definitions: %w", err)
		}
	}
	seen := map[string]bool{}
	for _, def := range definitions {
		name := def.Function.Name
		if _, ok := allowed[name]; !ok || seen[name] {
			return nil, fmt.Errorf("unexpected Hermes tool %q", name)
		}
		seen[name] = true
	}
	return seen, nil
}

func checkReturnedTools(raw json.RawMessage, offered map[string]bool) (bool, error) {
	var res struct {
		Choices []struct {
			Message struct {
				ToolCalls []struct{ Function struct{ Name string } } `json:"tool_calls"`
			}
		}
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return false, fmt.Errorf("read model gateway response: %w", err)
	}
	acted := false
	for _, choice := range res.Choices {
		for _, call := range choice.Message.ToolCalls {
			if !offered[call.Function.Name] {
				return false, fmt.Errorf("model requested an unprojected tool %q", call.Function.Name)
			}
			acted = acted || !isQuestionTool(call.Function.Name)
		}
	}
	return acted, nil
}

func isQuestionTool(name string) bool {
	return name == "ask" || name == "choose"
}

func (s *Server) serveTool(w http.ResponseWriter, r *http.Request, a *Admission) error {
	var call struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Key       string          `json:"key"`
	}
	if err := httpapi.Decode(r, &call); err != nil {
		return fmt.Errorf("decode Hermes tool request: %w", err)
	}
	set, ok := a.allowed[call.Name]
	if !ok || set == "" || a.probe != nil {
		return fmt.Errorf("tool is outside the admitted projection")
	}
	c := toolClient(s, a)
	res, err := c.Invoke(a.ctx, thv1.InvokeReq{Run: a.Run, Digest: a.Digest, Toolset: set,
		Tool: call.Name, Arguments: call.Arguments, Key: call.Key, Language: string(a.language)})
	if err != nil {
		if set == "terminal" && herrors.CodeOf(err) == herrors.CodeUnavailable {
			err = herrors.New(herrors.CodeUncertain, "err.terminal-uncertain")
		}
		return writeToolRefusal(w, err)
	}
	return writeToolResult(s, w, a, call.Name, res.Result)
}

func writeToolResult(s *Server, w http.ResponseWriter, a *Admission, name string, result json.RawMessage) error {
	if emitsOwnerRequest(a.allowed[name], name) {
		if err := s.ownerEvent(a, result, name); err != nil {
			return err
		}
	}
	if name == "skills_read" || name == "skills_resource" || name == "skills_search" {
		link, err := preserveSkillLink(result)
		if err != nil {
			return err
		}
		result = link
	}
	httpapi.WriteJSON(w, result)
	return nil
}

func emitsOwnerRequest(toolset, name string) bool {
	if toolset == "connectors" {
		return slices.Contains([]string{"connectors_begin", "connectors_delete", "connectors_edit"}, name)
	}
	return slices.Contains([]string{"ownerreq", "files", "terminal", "skills", "memory"}, toolset)
}

func toolClient(s *Server, a *Admission) *thv1.Client {
	const timeout = 75 * time.Second
	return &thv1.Client{T: thv1.HTTP{C: httpapi.NewClientTimeout(s.deps.Rendered.ToolURL, a.Token, timeout)}}
}

func writeToolRefusal(w http.ResponseWriter, err error) error {
	var refusal *herrors.Error
	if !errors.As(err, &refusal) || refusal.Code == herrors.CodeUnavailable {
		return fmt.Errorf("tool hub: %w", err)
	}
	result := map[string]any{"reason": refusal.Key, "error": locale.T(locale.EN, refusal.Key)}
	if refusal.Code == herrors.CodeUncertain {
		result["code"], result["retryable"] = string(refusal.Code), false
	}
	if finding := skillFindingDetails(refusal.Details); finding != nil {
		result["details"] = finding
	}
	httpapi.WriteJSON(w, result)
	return nil
}

func skillFindingDetails(details map[string]any) map[string]any {
	file, hasFile := details["file"].(string)
	rule, hasRule := details["rule"].(string)
	line, hasLine := details["line"].(float64)
	if !hasFile || !hasRule || !hasLine {
		return nil
	}
	return map[string]any{"file": file, "line": line, "rule": rule}
}

func (s *Server) ownerEvent(a *Admission, result json.RawMessage, name string) error {
	var res struct {
		Request  string `json:"request_id"`
		State    string `json:"state"`
		Deadline int64  `json:"deadline"`
		Durable  bool   `json:"durable"`
	}
	if err := json.Unmarshal(result, &res); err != nil {
		return fmt.Errorf("decode owner tool result: %w", err)
	}
	if res.State != "pending" || res.Request == "" {
		return nil
	}
	set := a.allowed[name]
	durable := set == "memory" || set == "connectors" && res.Durable
	body, err := json.Marshal(map[string]any{"request": res.Request, "deadline": res.Deadline, "durable": durable})
	if err != nil {
		return fmt.Errorf("encode owner request event: %w", err)
	}
	return s.report(a, "owner-request", string(body))
}
