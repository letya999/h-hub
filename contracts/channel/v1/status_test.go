package v1

import "testing"

func validStatus() OperationStatus {
	return OperationStatus{Operation: "op-1", Owner: "owner", Kind: "connector-install", Title: "Notion",
		StartedAt: 10, Revision: 1,
		Steps: []OperationStep{{ID: "review", Label: "Review", State: StepDone, Started: 10, Finished: 12},
			{ID: "build", Label: "Build", State: StepRunning, Started: 12, Bound: 300}}}
}

func TestOperationStatusValidatesShape(t *testing.T) {
	t.Parallel()
	if !validStatus().Valid() {
		t.Fatal("a well-formed snapshot was refused")
	}
	bad := validStatus()
	bad.Steps[1].Finished = bad.Steps[1].Started - 1
	if bad.Valid() {
		t.Fatal("a step finishing before it started was accepted")
	}
	two := validStatus()
	two.Steps = append(two.Steps, OperationStep{ID: "verify", Label: "Verify", State: StepRunning})
	if two.Valid() {
		t.Fatal("two simultaneously running steps were accepted")
	}
	out := validStatus()
	out.Steps[1].State = StepDone
	out.Steps[1].Finished = 20
	out.Outcome = &OperationResult{State: "done"}
	out.Notify = true
	if !out.Valid() {
		t.Fatal("a notified terminal snapshot was refused")
	}
	out.Notify = false
	if out.Valid() {
		t.Fatal("a terminal snapshot without notification was accepted")
	}
	open := validStatus()
	open.Outcome = &OperationResult{State: "done"}
	if open.Valid() {
		t.Fatal("an outcome with a running step was accepted")
	}
	dup := validStatus()
	dup.Steps[1].ID = dup.Steps[0].ID
	if dup.Valid() {
		t.Fatal("duplicate step identifiers were accepted")
	}
}
