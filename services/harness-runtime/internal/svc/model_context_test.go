package svc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	mv1 "github.com/letya999/h-hub/contracts/model/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/harness-runtime/internal/config"
	"github.com/letya999/h-hub/shared/httpapi"
)

func TestModelReceivesOnlyCurrentToolNamesAndConversation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, tools, inventory string }{
		{"empty passport", "[]", "[]"},
		{"narrower child", `[{"type":"function","function":{"name":"todo_list"}}]`, `["todo_list"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			body := `{"instructions":"internal-control-marker","metadata":{"internal":"host-marker"},"messages":[
				{"role":"system","content":"host-marker /mnt/c upstream-profile"},
				{"role":"developer","content":"internal-control-marker"},
				{"role":"user","content":[{"type":"text","text":"my own /mnt/c note"}]},
				{"role":"assistant","reasoning_content":"internal-control-marker","tool_calls":[{"id":"call-1","type":"function","function":{"name":"todo_list","arguments":"{}"}}]},
				{"role":"tool","tool_call_id":"call-1","content":"a previous result"}],"tools":` + tc.tools + `}`
			observed := make(chan json.RawMessage, 1)
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var call mv1.CompleteReq
				if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
					t.Error(err)
				}
				observed <- call.Request
				httpapi.WriteJSON(w, mv1.CompleteResp{Response: json.RawMessage(`{"choices":[{"message":{"content":"ok"}}]}`)})
			}))
			t.Cleanup(provider.Close)
			s := New("runtime", Deps{Rendered: config.Rendered{ModelURL: provider.URL, TimeoutMS: 5000}})
			a := &Admission{Run: "run", Token: "scoped", ctx: t.Context(),
				allowed: map[string]string{"delegate_task": "", "todo_list": ""},
				projected: []thv1.ToolInfo{
					{Name: "delegate_task", CatalogReferences: []string{"hidden-workflow-marker"}},
					{Name: "todo_list", CatalogReferences: []string{"offered-workflow-marker"}},
				}}
			if err := s.serveModel(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), a); err != nil {
				t.Fatal(err)
			}
			select {
			case raw := <-observed:
				checkModelContext(t, raw, body, tc.inventory)
			default:
				t.Fatal("admitted conversation never reached the provider")
			}
		})
	}
}

func checkModelContext(t *testing.T, raw json.RawMessage, original, inventory string) {
	t.Helper()
	for _, private := range []string{"host-marker", "internal-control-marker", "upstream-profile", "delegate_task", "hidden-workflow-marker"} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("provider received private context %q", private)
		}
	}
	var got, before struct{ Messages []map[string]any }
	if err := json.Unmarshal(raw, &got); err != nil || len(got.Messages) != 4 {
		t.Fatalf("provider messages: count=%d, err=%v", len(got.Messages), err)
	}
	system, ok := got.Messages[0]["content"].(string)
	if !ok || got.Messages[0]["role"] != "system" || !strings.Contains(system, "Available tools: "+inventory) {
		t.Fatalf("provider system message lacks the current inventory %s: %q", inventory, system)
	}
	const action = "call the tool and report its result"
	if strings.Contains(system, action) != (inventory != "[]") {
		t.Fatalf("provider action guidance does not match the offered tools %s", inventory)
	}
	if strings.Contains(system, "offered-workflow-marker") != (inventory == `["todo_list"]`) {
		t.Fatalf("provider workflow guidance does not match the offered tools %s", inventory)
	}
	if err := json.Unmarshal([]byte(original), &before); err != nil {
		t.Fatal(err)
	}
	delete(before.Messages[3], "reasoning_content")
	if !reflect.DeepEqual(got.Messages[1:], before.Messages[2:]) {
		t.Fatal("the model lost a conversation message or tool result")
	}
}

func TestModelRefusesMissingConversation(t *testing.T) {
	t.Parallel()
	_, err := conversationMessages(json.RawMessage(`[{"role":"system","content":"cached setup"}]`), "space")
	if err == nil {
		t.Fatal("a request containing only native setup reached the model")
	}
}

func TestModelRechecksGenericApprovalForAnOfferedRecipe(t *testing.T) {
	t.Parallel()
	const recipe = "operator:reference-time@2026.7.10"
	const begin = "connectors_begin"
	const called = `{"choices":[{"message":{"tool_calls":[{"function":{"name":"connectors_begin","arguments":"{}"}}]}}]}`
	var observed atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var call mv1.CompleteReq
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
			t.Error(err)
		}
		observed.Add(1)
		result := `{"choices":[{"message":{"tool_calls":[{"function":{"name":"ask","arguments":"{}"}}]}}]}`
		if strings.Contains(string(call.Request), "Recheck the latest request") {
			raw := string(call.Request)
			if strings.Contains(raw, "prior-refusal") || !strings.Contains(raw, "verified-catalog-result") || !strings.Contains(raw, "Keep my timezone") {
				t.Error("catalog retry must keep conversation context and real tool evidence without the prior catalog guess")
			}
			result = called
		}
		httpapi.WriteJSON(w, mv1.CompleteResp{Response: json.RawMessage(result)})
	}))
	t.Cleanup(provider.Close)
	s := New("runtime", Deps{Rendered: config.Rendered{ModelURL: provider.URL, TimeoutMS: 5000}})
	a := &Admission{Run: "run", Token: "scoped", ctx: t.Context(), allowed: map[string]string{begin: "connectors", "ask": "ownerreq"},
		projected: []thv1.ToolInfo{{Name: begin, CatalogReferences: []string{recipe}}}}
	input := `{"messages":[{"role":"user","content":"Keep my timezone"},
		{"role":"assistant","tool_calls":[{"id":"call-1","function":{"name":"connectors_begin","arguments":"{}"}}]},
		{"role":"tool","tool_call_id":"call-1","content":"verified-catalog-result"},
		{"role":"assistant","content":"prior-refusal ` + recipe + `"},
		{"role":"user","content":"Connect ` + recipe + ` as clock"}],"tools":[{"function":{"name":"connectors_begin"}},{"function":{"name":"ask"}}]}`
	recorder := httptest.NewRecorder()
	if err := s.serveModel(recorder, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(input)), a); err != nil {
		t.Fatal(err)
	}
	if observed.Load() != 2 || !strings.Contains(recorder.Body.String(), `"name":"connectors_begin"`) {
		t.Fatalf("provider calls=%d, response=%s", observed.Load(), recorder.Body)
	}
}

func TestModelRefusesUnrecognizedHistoryRole(t *testing.T) {
	t.Parallel()
	_, err := conversationMessages(json.RawMessage(`[{"role":"user","content":"hello"},{"role":"control","content":"private"}]`), "space")
	if err == nil {
		t.Fatal("an unrecognized control message reached the model")
	}
}
