package svc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	hv1 "github.com/letya999/h-hub/contracts/harness/v1"
	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	tv1 "github.com/letya999/h-hub/contracts/task/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/harness-runtime/internal/config"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestCancelUnknownRun(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.harness-admit.unknown-run-refused")
	payload, err := json.Marshal(idv1.RunClaims{Run: "r", Job: "j", Space: "s", Owner: "o"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(context.Background(), principalKey{},
		httpapi.Principal{Aud: []string{"harness-runtime"}, Payload: payload})
	s := New("harness-runtime", Deps{Rendered: config.Rendered{Space: "s"}})
	_, err = s.cancelRun(ctx, hv1.CancelRunReq{Run: "r"})
	testkit.Deny(t, "adr.harness-admit.unknown-run-refused", herrors.CodeOf(err) == herrors.CodeNotFound)
	foreign := New("harness-runtime", Deps{Rendered: config.Rendered{Space: "other"}})
	_, err = foreign.submitRun(ctx, hv1.SubmitRunReq{Run: "r", Job: "j", Space: "s"})
	if herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("admission for another runtime's space: %v", err)
	}
}

func TestToolCallArgumentsWireString(t *testing.T) {
	t.Parallel()
	wire := `{"role":"assistant","tool_calls":[{"id":"c1","function":{"name":"ask","arguments":"{\"question\":\"q\"}"}}]}`
	var message map[string]json.RawMessage
	if err := json.Unmarshal([]byte(wire), &message); err != nil {
		t.Fatal(err)
	}
	if err := indexToolCalls(message); err != nil {
		t.Fatal(err)
	}
	var calls []struct {
		Function struct{ Arguments string }
		Index    int
	}
	if err := json.Unmarshal(message["tool_calls"], &calls); err != nil || len(calls) != 1 || calls[0].Index != 0 {
		t.Fatalf("provider tool calls: %v %v", calls, err)
	}
	var parsed struct {
		Question string `json:"question"`
	}
	if err := json.Unmarshal(json.RawMessage(calls[0].Function.Arguments), &parsed); err != nil || parsed.Question != "q" {
		t.Fatalf("arguments must carry question q: %q, %v", parsed.Question, err)
	}
}

func TestConnectorEditReportsDurableApproval(t *testing.T) {
	t.Parallel()
	const token = "fixture-run-token"
	handlers := tv1.NewFake("fixture-owner").Handlers()
	mux := http.NewServeMux()
	mux.Handle("POST /v1/ReportRun", httpapi.Handle(token, tv1.Ops(handlers)["ReportRun"]))
	task := httptest.NewServer(mux)
	t.Cleanup(task.Close)
	s := New("harness-runtime", Deps{Rendered: config.Rendered{TaskURL: task.URL}})
	a := &Admission{Run: "run-1", Token: token, allowed: map[string]string{"connectors_edit": "connectors"}}
	result := json.RawMessage(`{"state":"pending","request_id":"req-resend","deadline":100,"durable":true}`)
	if err := writeToolResult(s, httptest.NewRecorder(), a, "connectors_edit", thv1.InvokeResp{Result: result}); err != nil {
		t.Fatal(err)
	}
	got, err := handlers.GetRun(t.Context(), tv1.GetRunReq{Run: a.Run})
	if err != nil {
		t.Fatal(err)
	}
	want := []tv1.RunEvent{{Seq: 1, Kind: "owner-request", Data: `{"deadline":100,"durable":true,"request":"req-resend"}`}}
	if !slices.Equal(got.Events, want) {
		t.Fatalf("connector approval events = %+v, want %+v", got.Events, want)
	}
}
