package v1

import "strings"

// OperationStatus is a full snapshot of one long-running operation,
// projected from the owning machine's transitions. Consumers render
// the highest Revision they have seen; intermediate revisions may be
// skipped without loss. No field carries secret material.
type OperationStatus struct {
	Operation    string           `json:"operation"`
	Owner        string           `json:"owner"`
	Conversation string           `json:"conversation"`
	Kind         string           `json:"kind"`
	Title        string           `json:"title"`
	Steps        []OperationStep  `json:"steps"`
	StartedAt    int64            `json:"started_at"`
	Outcome      *OperationResult `json:"outcome,omitempty"`
	Notify       bool             `json:"notify,omitempty"`
	Revision     int64            `json:"revision"`
}

type OperationStep struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	State    string `json:"state"` // pending | running | waiting-user | done | failed | skipped
	Started  int64  `json:"started,omitempty"`
	Finished int64  `json:"finished,omitempty"`
	Bound    int64  `json:"bound,omitempty"`   // hard limit: the machine state's deadline
	Typical  string `json:"typical,omitempty"` // measured p50-p90 range, shown only with enough samples
	Detail   string `json:"detail,omitempty"`  // counts and typed reasons, never credentials
	Action   string `json:"action,omitempty"`  // a transition the machine permits: cancel | retry | open-form
}

type OperationResult struct {
	State  string `json:"state"` // done | failed | cancelled | expired
	Detail string `json:"detail,omitempty"`
}

type PublishStatusReq struct {
	Status OperationStatus `json:"status"`
}
type PublishStatusResp struct {
	OK bool `json:"ok"`
}

const (
	StepPending     = "pending"
	StepRunning     = "running"
	StepWaitingUser = "waiting-user"
	StepDone        = "done"
	StepFailed      = "failed"
	StepSkipped     = "skipped"
)

func stepStateValid(state string) bool {
	switch state {
	case StepPending, StepRunning, StepWaitingUser, StepDone, StepFailed, StepSkipped:
		return true
	}
	return false
}

// Valid enforces the shape every producer must publish: one running
// or waiting step at most while the operation is open, monotone time
// fields inside a step, and no empty identity fields.
func (s OperationStatus) Valid() bool {
	if s.Operation == "" || s.Owner == "" || s.Kind == "" || s.Revision <= 0 || s.StartedAt <= 0 ||
		len(s.Steps) == 0 || strings.ContainsAny(s.Kind+s.Title, "\x00") {
		return false
	}
	active, ok := s.validSteps()
	if !ok {
		return false
	}
	if s.Outcome == nil {
		return active <= 1
	}
	return s.validOutcome(active)
}

func (s OperationStatus) validSteps() (int, bool) {
	active := 0
	ids := map[string]bool{}
	for _, step := range s.Steps {
		if step.ID == "" || !stepStateValid(step.State) || ids[step.ID] {
			return 0, false
		}
		ids[step.ID] = true
		if step.State == StepRunning || step.State == StepWaitingUser {
			active++
		}
		if step.Finished != 0 && step.Started != 0 && step.Finished < step.Started {
			return 0, false
		}
	}
	return active, true
}

func (s OperationStatus) validOutcome(active int) bool {
	switch s.Outcome.State {
	case "done", "failed", "cancelled", "expired":
	default:
		return false
	}
	return active == 0 && s.Notify
}
