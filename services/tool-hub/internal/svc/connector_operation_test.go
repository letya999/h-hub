package svc

import (
	"slices"
	"strings"
	"testing"
	"time"

	chv1 "github.com/letya999/h-hub/contracts/channel/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestRemovalStatusDistinguishesUnverifiedResources(t *testing.T) {
	t.Parallel()
	approved := time.Unix(1000, 0)
	a := ownerreq.ApprovedAction{Request: "req-proof", Owner: "owner", Conversation: "conversation",
		AcceptedAt: approved, Deadline: approved.Add(removalLimit)}
	items := []thv1.ConnectorInfo{{Target: "clock", Receipt: true}, {Target: "metrics"}}
	active := projectRemoval(a, items, 2, approved)
	final := projectRemoval(a, items, 2, a.Deadline)
	if !active.Valid() || !final.Valid() || active.Revision >= final.Revision ||
		active.Outcome != nil || final.Outcome == nil || final.Outcome.State != "failed" ||
		!strings.Contains(final.Steps[0].Detail, "Removed: clock") ||
		!strings.Contains(final.Steps[0].Detail, "Background retries continue for metrics") {
		t.Fatalf("partial removal was not reported accurately: %+v", final)
	}
}

func operationView(stage string, history []attemptTransition) attemptOperationView {
	return attemptOperationView{
		id: "7", target: "proofbridge", owner: "owner", conversation: "conv",
		stage: stage, language: "ru", expires: time.Unix(2000, 0), history: history, revision: int64(len(history)),
	}
}

func attemptHistory(rows ...string) []attemptTransition {
	out := make([]attemptTransition, 0, len(rows))
	for i, state := range rows {
		out = append(out, attemptTransition{toState: state, at: time.Unix(int64(1000+i*10), 0)})
	}
	return out
}

func TestAttemptOperationProjectsTheMachineStage(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.operation-status.projection")
	created := time.Unix(1000, 0)
	for _, tc := range []struct {
		stage, outcome  string
		notify          bool
		history, states []string
	}{
		{"building", "", false, []string{"approved", "slot-reserved", "building"}, []string{"running", "pending", "pending"}},
		{"form-open", "", true, []string{"approved", "built", "form-open"}, []string{"done", "waiting-user", "pending"}},
		{"ready", "done", true, []string{"approved", "built", "verifying", "ready"}, []string{"done", "done", "done"}},
		{"failed", "failed", true, []string{"approved", "built", "form-open", "verifying", "failed"}, []string{"done", "done", "failed"}},
		{"cancelled", "cancelled", true, []string{"approved", "cancelled"}, []string{"failed", "skipped", "skipped"}},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			t.Parallel()
			status := projectAttemptOperation(operationView(tc.stage, attemptHistory(tc.history...)), created)
			if !status.Valid() || status.Language != "ru" || status.Notify != tc.notify || !slices.EqualFunc(status.Steps, tc.states,
				func(step chv1.OperationStep, want string) bool { return step.State == want }) {
				t.Fatalf("unexpected operation cards: %+v", status)
			}
			assertOperationOutcome(t, status, tc.stage, tc.outcome)
		})
	}
}

func assertOperationOutcome(t *testing.T, status chv1.OperationStatus, stage, want string) {
	t.Helper()
	outcome := ""
	if status.Outcome != nil {
		outcome = status.Outcome.State
		if stage == "failed" && status.Outcome.Detail != "verify" {
			t.Fatalf("failure lost its recorded step: %+v", status.Outcome)
		}
	}
	if outcome != want {
		t.Fatalf("operation outcome = %q, want %q", outcome, want)
	}
	if stage == "building" && status.Steps[0].Bound != 2000 || stage == "ready" && status.Steps[0].Finished <= status.Steps[0].Started {
		t.Fatalf("operation stage lost timing: %+v", status.Steps[0])
	}
}
