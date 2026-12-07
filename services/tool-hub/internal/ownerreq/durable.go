package ownerreq

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	orv1 "github.com/letya999/h-hub/contracts/ownerreq/v1"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/log"
)

const durablePrefix = "durable/"

var ErrAwaitingExternalInput = fsm.ErrEffectWaiting

type ApprovedAction struct {
	Request, Owner, Space, Job, Run, Key, Conversation, Language string
	AcceptedAt, Deadline                                         time.Time
	LastClaim                                                    bool
}

func DurableActionKey(stored string) (string, bool) { return strings.CutPrefix(stored, durablePrefix) }
func (r request) durable() bool                     { return strings.HasPrefix(r.action, durablePrefix) }
func (r request) replaysAnswer() bool {
	return r.durable() && r.state != "pending" && r.state != "expired"
}

func (s *Server) answerResponse(r request) orv1.AnswerResp {
	action, durable := DurableActionKey(r.action)
	return orv1.AnswerResp{Request: r.id, State: r.state, Outcome: r.actionResult,
		StatusProjected: durable && r.answer == "yes" && s.deps.ProjectsAction != nil && s.deps.ProjectsAction(action)}
}

func (r request) jobOutcome() (string, string) {
	if r.state == "failed" || r.actionResult == "channel.owner-action-failed" {
		r.state, r.actionResult = "failed", "channel.owner-action-failed"
	}
	return r.state, locale.T(locale.FromText(r.prompt, locale.EN), r.actionResult)
}

func (s *Server) applyApprovedAction(ctx context.Context, id string, last bool) (string, error) {
	r, err := s.load(ctx, id)
	if err != nil {
		return "", err
	}
	key, ok := DurableActionKey(r.action)
	if !ok || r.state != "applying" || r.answer != "yes" || !r.usedAt.Valid || s.deps.ApprovedAction == nil {
		return "", fmt.Errorf("invalid approved action binding")
	}
	ctx = log.Correlate(ctx, cmp.Or(r.run, r.id))
	return s.deps.ApprovedAction(ctx, ApprovedAction{Request: id, Owner: r.owner, Space: r.space, Job: r.job, Run: r.run, Key: key, Conversation: r.conv,
		AcceptedAt: r.usedAt.Time, Deadline: r.deadline, LastClaim: last, Language: string(locale.FromText(r.prompt, locale.EN))})
}

func (s *Server) settleApprovedAction(ctx context.Context, tx *sql.Tx, id, result string) error {
	event := "finish"
	if result == "" {
		event = "fail"
	}
	err := s.m.Transition(ctx, tx, fsm.Request{ID: id, Event: event, Actor: requestMachineKind, At: s.deps.Now()},
		func(ctx context.Context, tx *sql.Tx, ch fsm.Change) error {
			if _, err := tx.ExecContext(ctx, `UPDATE owner_requests SET action_result=$2 WHERE id=$1`, ch.ID, result); err != nil {
				return fmt.Errorf("save approved outcome: %w", err)
			}
			return nil
		})
	if err != nil {
		return fmt.Errorf("settle approved action: %w", err)
	}
	return nil
}
