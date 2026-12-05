package svc

import (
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

func stepState(t *testing.T, status chv1.OperationStatus, id string) string {
	t.Helper()
	for _, step := range status.Steps {
		if step.ID == id {
			return step.State
		}
	}
	t.Fatalf("step %s missing", id)
	return ""
}

func TestAttemptOperationProjectsTheMachineStage(t *testing.T) { //nolint:gocognit,cyclop // one durable state-machine mapping; splitting would obscure the stage order
	t.Parallel()
	testkit.Req(t, "adr.operation-status.projection")
	created := time.Unix(1000, 0)

	mid := projectAttemptOperation(operationView("building", attemptHistory("approved", "slot-reserved", "building")), created)
	if !mid.Valid() {
		t.Fatal("a mid-build snapshot was invalid")
	}
	if stepState(t, mid, "prepare") != chv1.StepRunning || stepState(t, mid, "credential") != chv1.StepPending {
		t.Fatal("build stage must show prepare running and credential pending")
	}
	if mid.Notify || mid.Outcome != nil {
		t.Fatal("a quiet mid-operation snapshot must not notify")
	}
	if mid.Steps[0].Bound != 2000 {
		t.Fatal("the running step must carry the machine deadline as its bound")
	}

	form := projectAttemptOperation(operationView("form-open", attemptHistory("approved", "built", "form-open")), created)
	if !form.Valid() || !form.Notify {
		t.Fatal("a form wait must produce a valid notifying snapshot")
	}
	if stepState(t, form, "credential") != chv1.StepWaitingUser || stepState(t, form, "prepare") != chv1.StepDone {
		t.Fatal("form-open must wait on the user with prepare done")
	}

	ready := projectAttemptOperation(operationView("ready", attemptHistory("approved", "built", "verifying", "ready")), created)
	if !ready.Valid() || ready.Outcome == nil || ready.Outcome.State != "done" || !ready.Notify {
		t.Fatal("a finished operation must notify its outcome")
	}
	for _, step := range ready.Steps {
		if step.State != chv1.StepDone {
			t.Fatalf("a finished operation has step %s in %s", step.ID, step.State)
		}
	}
	if ready.Steps[0].Finished <= ready.Steps[0].Started {
		t.Fatal("a finished step must end after it started")
	}
}

func TestAttemptOperationFailureMarksOnlyTheBrokenStep(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.operation-status.projection")
	created := time.Unix(1000, 0)
	failed := projectAttemptOperation(operationView("failed",
		attemptHistory("approved", "built", "form-open", "verifying", "failed")), created)
	if !failed.Valid() {
		t.Fatal("a failed snapshot was invalid")
	}
	if stepState(t, failed, "prepare") != chv1.StepDone ||
		stepState(t, failed, "credential") != chv1.StepDone ||
		stepState(t, failed, "verify") != chv1.StepFailed {
		t.Fatal("failure in verification must fail only the verify step")
	}
	if failed.Outcome == nil || failed.Outcome.State != "failed" {
		t.Fatal("the outcome must carry the failure")
	}

	cancelled := projectAttemptOperation(operationView("cancelled", attemptHistory("approved", "cancelled")), created)
	if !cancelled.Valid() || stepState(t, cancelled, "prepare") != chv1.StepFailed {
		t.Fatal("a cancelled prepare must not fabricate later progress")
	}
	if stepState(t, cancelled, "verify") != chv1.StepSkipped {
		t.Fatal("steps never reached must be skipped, not failed")
	}
}
