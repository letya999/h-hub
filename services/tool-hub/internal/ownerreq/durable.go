package ownerreq

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	orv1 "github.com/letya999/h-hub/contracts/ownerreq/v1"
	"github.com/letya999/h-hub/shared/locale"
)

const durablePrefix = "durable/"

var ErrAwaitingExternalInput = errors.New("approved action awaits external input")

type ApprovedAction struct {
	Request, Owner, Space, Job, Key, Conversation, Language string
	AcceptedAt                                              time.Time
}

func (r request) durable() bool { return strings.HasPrefix(r.action, durablePrefix) }
func (r request) replaysAnswer() bool {
	return r.durable() && (r.state == "answered" || r.state == "denied")
}

func (r request) answerResponse() orv1.AnswerResp {
	return orv1.AnswerResp{Request: r.id, State: r.state, Outcome: r.actionResult}
}

func (r request) jobOutcome() (string, string) {
	if !r.durable() || r.state != "answered" {
		return r.state, ""
	}
	if r.actionResult == "" {
		return "pending", ""
	}
	return r.state, locale.T(locale.FromText(r.prompt, locale.EN), r.actionResult)
}

func (s *Server) applyApprovedAction(ctx context.Context, id string) (bool, error) {
	r, err := s.load(ctx, id)
	if err != nil {
		return false, err
	}
	key, ok := strings.CutPrefix(r.action, durablePrefix)
	if !ok || r.state != "answered" || r.answer != "yes" || !r.usedAt.Valid || s.deps.ApprovedAction == nil {
		return false, fmt.Errorf("invalid approved action binding")
	}
	if r.actionResult != "" {
		return true, nil
	}
	result, err := s.deps.ApprovedAction(ctx, ApprovedAction{Request: id, Owner: r.owner, Space: r.space, Job: r.job, Key: key, Conversation: r.conv,
		AcceptedAt: r.usedAt.Time, Language: string(locale.FromText(r.prompt, locale.EN))})
	if errors.Is(err, ErrAwaitingExternalInput) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("apply approved action: %w", err)
	}
	if result == "" {
		return false, fmt.Errorf("approved action did not return an outcome")
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE owner_requests SET action_result=$2 WHERE id=$1 AND action_result=''`, id, result); err != nil {
		return false, fmt.Errorf("save durable outcome: %w", err)
	}
	return true, nil
}
