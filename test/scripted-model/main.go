// scripted-model is an OpenAI-compatible deterministic test endpoint.
package main

import (
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func main() {
	mux := http.NewServeMux()
	m := &model{scripts: newScriptStore()}
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/v1/chat/completions", m.completions)
	mux.HandleFunc("POST /v1/scenarios", m.loadScenario)
	mux.HandleFunc("GET /v1/scenarios/{id}/verify", m.verifyScenario)
	mux.HandleFunc("PUT /v1/recipe-drafts/{anchor}", m.loadDraftOverride)
	log.Fatal(http.ListenAndServe(":9000", mux)) //nolint:gocritic // process exit
}

func (m *model) completions(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model    string                                     `json:"model"`
		Messages []message                                  `json:"messages"`
		Tools    []struct{ Function struct{ Name string } } `json:"tools"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	input := ""
	for _, m := range req.Messages {
		if m.Role == "user" {
			input = m.Content
		}
	}
	if input == "recall my markers" {
		input = recallMarkers(req.Messages)
	}
	if input == "list my current tools" {
		var names []string
		for _, tool := range req.Tools {
			names = append(names, tool.Function.Name)
		}
		if !matchesSpaceContext(req.Messages, names) {
			http.Error(w, "system context differs from the space instructions or offered schemas", http.StatusBadRequest)
			return
		}
		input = "tools [" + strings.Join(names, ",") + "]"
	}
	if strings.HasPrefix(input, "scenario:") {
		m.scriptCompletion(w, r, input, req.Messages)
		return
	}
	if len(req.Messages) > 0 && req.Messages[0] == (message{Role: "system", Content: thv1.RecipeFactsPrompt}) {
		m.recipeDraftCompletion(w, input)
		return
	}
	defaultCompletion(w, r, input)
}

func (m *model) loadDraftOverride(w http.ResponseWriter, r *http.Request) {
	anchor := r.PathValue("anchor")
	pin, err := hex.DecodeString(anchor)
	raw, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil || len(pin) != 32 || readErr != nil || !json.Valid(raw) {
		http.Error(w, "invalid draft fixture", http.StatusBadRequest)
		return
	}
	m.draftOverrides.Store(anchor, raw)
	w.WriteHeader(http.StatusNoContent)
}

func (m *model) recipeDraftCompletion(w http.ResponseWriter, input string) {
	var facts []thv1.RecipeFact
	dec := json.NewDecoder(strings.NewReader(input))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&facts); err != nil || len(facts) == 0 {
		http.Error(w, "missing normalized recipe facts", http.StatusBadRequest)
		return
	}
	ids := make([]string, 0, len(facts))
	for _, fact := range facts {
		ids = append(ids, fact.ID)
	}
	selected, err := json.Marshal(thv1.RecipeFactSelection{Facts: ids})
	if err != nil {
		http.Error(w, "cannot encode fact selection", http.StatusInternalServerError)
		return
	}
	if override, ok := m.draftOverrides.LoadAndDelete(facts[0].Anchor); ok {
		fixture, valid := override.([]byte)
		if !valid {
			http.Error(w, "bad draft fixture", http.StatusInternalServerError)
			return
		}
		selected = fixture
	}
	writeJSON(w, map[string]any{
		"choices": []map[string]any{{"message": message{Role: "assistant", Content: string(selected)}, "finish_reason": "stop"}},
		"usage":   usageOf(int64(len(input)+len(selected)+3) / 4),
	})
}

func matchesSpaceContext(messages []message, names []string) bool {
	if len(messages) == 0 || messages[0].Role != "system" || slices.ContainsFunc(messages[1:], isControlMessage) {
		return false
	}
	prompt := messages[0].Content
	for _, private := range []string{"private workspace fixture", "Hermes runtime environment", "api_server"} {
		if strings.Contains(prompt, private) {
			return false
		}
	}
	return strings.Contains(prompt, "public space persona") && strings.Contains(prompt, "public space instructions") &&
		inventoryMatches(prompt, names)
}

func isControlMessage(m message) bool {
	return m.Role == "developer" || m.Role == "system"
}

func inventoryMatches(prompt string, names []string) bool {
	_, list, ok := strings.Cut(prompt, "\n\nAvailable tools: ")
	var visible []string
	return ok && strings.HasPrefix(list, "[") && json.Unmarshal([]byte(list), &visible) == nil &&
		slices.Equal(visible, slices.Sorted(slices.Values(names)))
}

func recallMarkers(history []message) string {
	var markers []string
	for _, m := range history {
		if value, ok := strings.CutPrefix(m.Content, "remember marker "); m.Role == "user" && ok {
			markers = append(markers, value)
		}
	}
	return "markers " + strings.Join(markers, "/")
}

func defaultCompletion(w http.ResponseWriter, r *http.Request, input string) {
	// "slow:<ms> <text>" holds the turn open for kill/cancel tests;
	// "burn:<n> <text>" reports n spent tokens for ceiling tests;
	// "nousage: <text>" omits the usage block (estimate path).
	var ok bool
	input, ok = slowInput(r, input)
	if !ok {
		return
	}
	answer, burn, nousage := scriptedAnswer(input)
	resp := map[string]any{
		"choices": []map[string]any{{
			"index":         0,
			"message":       map[string]string{"role": "assistant", "content": answer},
			"finish_reason": "stop",
		}},
	}
	if burn > 0 {
		resp["usage"] = usageOf(burn)
	} else if !nousage {
		prompt := int64(len(input)+3) / 4
		resp["usage"] = usageOf(prompt + int64(len(answer)+3)/4)
	}
	writeJSON(w, resp)
}

// scriptedAnswer strips the test directives and returns the answer
// text, the forced token spend and the omit-usage flag.
func scriptedAnswer(input string) (answer string, burn int64, nousage bool) {
	text := input
	if rest, cut := strings.CutPrefix(text, "burn:"); cut {
		if num, tail, found := strings.Cut(rest, " "); found {
			if n, err := strconv.ParseInt(num, 10, 64); err == nil && n > 0 {
				burn = n
				text = tail
			}
		}
	}
	if tail, cut := strings.CutPrefix(text, "nousage:"); cut {
		nousage = true
		text = strings.TrimSpace(tail)
	}
	return "answer: " + text, burn, nousage
}

func usageOf(total int64) map[string]int64 {
	return map[string]int64{
		"prompt_tokens":     total / 2,
		"completion_tokens": total - total/2,
		"total_tokens":      total,
	}
}

func slowInput(r *http.Request, input string) (string, bool) {
	rest, slow := strings.CutPrefix(input, "slow:")
	if !slow {
		return input, true
	}
	num, tail, found := strings.Cut(rest, " ")
	if !found {
		return input, true
	}
	d, err := strconv.Atoi(num)
	if err != nil || d <= 0 || d > 300000 {
		return input, true
	}
	select {
	case <-time.After(time.Duration(d) * time.Millisecond):
		return tail, true
	case <-r.Context().Done():
		return "", false
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("encode: %v", err)
	}
}
