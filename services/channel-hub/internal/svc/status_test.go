package svc

import (
	"strings"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	"github.com/letya999/h-hub/shared/locale"
)

func installStatus(mut func(*cv1.OperationStatus)) cv1.OperationStatus {
	st := cv1.OperationStatus{
		Operation: "op-1", Kind: "connector-install", Owner: "u-1",
		Title: "proofbridge-basic", Revision: 3, StartedAt: 1000,
		Steps: []cv1.OperationStep{
			{ID: "prepare", Label: "Prepare", State: cv1.StepDone, Started: 1000, Finished: 1012},
			{ID: "credential", Label: "Credential", State: cv1.StepWaitingUser, Started: 1012, Bound: 2100},
			{ID: "verify", Label: "Verify", State: cv1.StepPending},
		},
	}
	if mut != nil {
		mut(&st)
	}
	return st
}

func TestRenderStatusCardWaiting(t *testing.T) {
	t.Parallel()
	card := renderStatusCard(locale.EN, installStatus(nil), 1100)
	for _, want := range []string{"Installing proofbridge-basic", "✓ Prepare", "12 s", "● Credential",
		"waiting for you", "17 min", "○ Verification"} {
		if !strings.Contains(card, want) {
			t.Fatalf("card misses %q:\n%s", want, card)
		}
	}
	if strings.Contains(card, "{") {
		t.Fatalf("unrendered placeholder:\n%s", card)
	}
}

func TestRenderStatusCardOutcome(t *testing.T) {
	t.Parallel()
	card := renderStatusCard(locale.EN, installStatus(func(st *cv1.OperationStatus) {
		st.Steps[1].State = cv1.StepDone
		st.Steps[1].Finished = 1052
		st.Steps[2].State = cv1.StepDone
		st.Steps[2].Started = 1052
		st.Steps[2].Finished = 1061
		st.Outcome = &cv1.OperationResult{State: "done"}
	}), 1061)
	if !strings.Contains(card, "connected in 1:01") || !strings.Contains(card, "✓ Credential") {
		t.Fatalf("outcome not rendered:\n%s", card)
	}
	failed := renderStatusCard(locale.EN, installStatus(func(st *cv1.OperationStatus) {
		st.Steps[2].State = cv1.StepFailed
		st.Outcome = &cv1.OperationResult{State: "failed", Detail: "verify"}
	}), 1100)
	if !strings.Contains(failed, "failed: Verification") || !strings.Contains(failed, "✗") {
		t.Fatalf("failure not rendered:\n%s", failed)
	}
}

func TestRenderStatusCardRussian(t *testing.T) {
	t.Parallel()
	card := renderStatusCard(locale.RU, installStatus(nil), 1100)
	if !strings.Contains(card, "Установка proofbridge-basic") || !strings.Contains(card, "ждём вашего действия") {
		t.Fatalf("russian catalog not applied:\n%s", card)
	}
}

func TestRenderStatusStepFallback(t *testing.T) {
	t.Parallel()
	card := renderStatusCard(locale.EN, installStatus(func(st *cv1.OperationStatus) {
		st.Steps[0].ID = "compile"
	}), 1100)
	if !strings.Contains(card, "Prepare") {
		t.Fatalf("unknown step id must fall back to the label:\n%s", card)
	}
}

func TestCurrentStatusStep(t *testing.T) {
	t.Parallel()
	if got := currentStatusStep(installStatus(nil)); got != "credential" {
		t.Fatalf("waiting step is current: %q", got)
	}
	terminal := installStatus(func(st *cv1.OperationStatus) {
		st.Steps[1].State = cv1.StepDone
		st.Outcome = &cv1.OperationResult{State: "done"}
	})
	if got := currentStatusStep(terminal); got != "" {
		t.Fatalf("terminal operation carries no current step: %q", got)
	}
}

func TestFormatElapsed(t *testing.T) {
	t.Parallel()
	if formatElapsed(locale.EN, 41) != "41 s" || formatElapsed(locale.RU, 41) != "41 с" || formatElapsed(locale.EN, 151) != "2:31" {
		t.Fatal("elapsed formatting must follow the card language")
	}
}
