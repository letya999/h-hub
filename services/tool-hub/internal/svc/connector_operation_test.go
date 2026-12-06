package svc

import (
	"slices"
	"testing"
	"time"

	chv1 "github.com/letya999/h-hub/contracts/channel/v1"
	"github.com/letya999/h-hub/shared/testkit"
)

func operationView(stage string, history []attemptTransition) attemptOperationView {
	return attemptOperationView{
		id: "7", target: "proofbridge", owner: "owner", conversation: "conv",
		stage: stage, expires: time.Unix(2000, 0), history: history, revision: int64(len(history)),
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
			if !status.Valid() || status.Notify != tc.notify || !slices.EqualFunc(status.Steps, tc.states,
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
	}
	if outcome != want {
		t.Fatalf("operation outcome = %q, want %q", outcome, want)
	}
	if stage == "building" && status.Steps[0].Bound != 2000 || stage == "ready" && status.Steps[0].Finished <= status.Steps[0].Started {
		t.Fatalf("operation stage lost timing: %+v", status.Steps[0])
	}
}
