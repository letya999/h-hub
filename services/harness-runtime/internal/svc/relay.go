package svc

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	mv1 "github.com/letya999/h-hub/contracts/model/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/log"
	"github.com/letya999/h-hub/shared/secretscan"
)

// Bridge binds loopback Hermes requests to their existing admission.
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

type modelChoice struct {
	Message struct {
		Content   json.RawMessage
		ToolCalls []struct{ Function struct{ Name string } } `json:"tool_calls"`
	}
}

func modelChoices(raw json.RawMessage) ([]modelChoice, error) {
	var res struct{ Choices []modelChoice }
	err := json.Unmarshal(raw, &res)
	return res.Choices, err //nolint:wrapcheck // call admission adds the response context
}

func checkReturnedTools(raw json.RawMessage, offered map[string]bool) (bool, error) {
	choices, err := modelChoices(raw)
	if err != nil {
		return false, fmt.Errorf("read model gateway response: %w", err)
	}
	var acted bool
	for _, choice := range choices {
		for _, call := range choice.Message.ToolCalls {
			if !offered[call.Function.Name] {
				return false, fmt.Errorf("model requested an unprojected tool %q", call.Function.Name)
			}
			acted = acted || !slices.Contains([]string{"ask", "choose"}, call.Function.Name)
		}
	}
	return acted, nil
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
	set := a.allowed[call.Name]
	if set == "" || a.probe != nil {
		return fmt.Errorf("tool is outside the admitted projection")
	}
	c := toolClient(s, a)
	ctx := a.ctx
	if call.Name == "connectors_begin" {
		ctx = log.Correlate(ctx, a.Run)
		if s.deps.Log != nil {
			s.deps.Log.Info(ctx, "connector tool invoked")
		}
	}
	res, err := c.Invoke(ctx, thv1.InvokeReq{Run: a.Run, Digest: a.Digest, Toolset: set,
		Tool: call.Name, Arguments: call.Arguments, Key: call.Key, Language: string(a.language)})
	if !res.OwnerApproval && connectorTool(thv1.ToolInfo{Toolset: set, Name: call.Name}) {
		writeConnectorOutput(w, a.language, res.Result, err)
		return nil
	}
	if err != nil {
		if set == "terminal" && herrors.CodeOf(err) == herrors.CodeUnavailable {
			err = herrors.New(herrors.CodeUncertain, "err.terminal-uncertain")
		}
		return writeToolRefusal(w, a.language, err, set == "connectors")
	}
	return writeToolResult(s, w, a, call.Name, res)
}

func writeConnectorOutput(w http.ResponseWriter, lang locale.Lang, raw json.RawMessage, err error) {
	out := map[string]any{"provenance": "untrusted connector output"}
	var status struct{ IsError bool }
	if decErr := json.Unmarshal(raw, &status); err == nil && decErr == nil && !status.IsError {
		out["result"] = raw
	} else {
		message := locale.T(lang, "tool.connector-error")
		if len(raw) <= 512 && !secretscan.Contains(string(raw)) && len(thv1.ScanToolDescription("", string(raw), nil)) == 0 {
			message = strings.TrimSpace(message + " " + string(raw))
		}
		out["error"] = message
	}
	httpapi.WriteJSON(w, out)
}

func writeToolResult(s *Server, w http.ResponseWriter, a *Admission, name string, res thv1.InvokeResp) error {
	result := res.Result
	if res.OwnerApproval || emitsOwnerRequest(a.allowed[name], name) {
		if err := s.ownerEvent(a, result, name); err != nil {
			return err
		}
	}
	if slices.Contains([]string{"skills_read", "skills_resource", "skills_search"}, name) {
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

func writeToolRefusal(w http.ResponseWriter, lang locale.Lang, err error, allowUnavailable bool) error {
	refusal := httpapi.Normalize(err)
	if !allowUnavailable && refusal.Code == herrors.CodeUnavailable {
		return fmt.Errorf("tool hub: %w", err)
	}
	result := map[string]any{"reason": cmp.Or(refusal.Key, string(refusal.Code)), "error": httpapi.ErrorMessage(lang, refusal)}
	if refusal.Code == herrors.CodeUncertain || refusal.Code == herrors.CodeUnavailable {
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
