package ownerreq

import (
	"context"
	"fmt"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/log"
)

func (s *Server) Loops(ctx context.Context, l *log.L) {
	lane := fsm.ClaimLane{Kind: requestMachineKind, Topic: approvedEffect, State: "applying",
		Lease: 4 * time.Minute, MaxAttempts: 3, Now: s.deps.Now, Wake: &s.wake}
	for range 4 {
		go fsm.RunClaimLane(ctx, s.db, lane, fsm.ClaimedAction{Run: s.applyApprovedAction, Settle: s.settleApprovedAction}, l)
	}
	s.wake.Run(ctx, s.deps.Now, func(ctx context.Context) (time.Time, error) {
		pass := fsm.OutboxPass{Now: s.deps.Now, Kind: requestMachineKind, SkipTopic: approvedEffect, Limit: 32, Retry: time.Second}
		fsm.DispatchOutbox(ctx, s.db, pass, s.execEffect, l)
		if _, err := s.m.Sweep(ctx, s.db, s.deps.Now(), 32, retractOnFinal); err != nil {
			return time.Time{}, fmt.Errorf("expire owner requests: %w", err)
		}
		return fsm.NextPostgresWork(ctx, s.db, requestMachineKind, approvedEffect)
	}, func(err error) { l.Error(ctx, "owner request schedule", err) })
}

func (s *Server) execEffect(ctx context.Context, f fsm.OutEffect) (bool, error) {
	switch f.Topic {
	case "check-request-job":
		rec, err := s.loadFresh(ctx, f.MachineID)
		return rec.state != "pending", err
	case "deliver-request":
		return s.deliver(ctx, f.MachineID)
	case "retract-request":
		return retract(ctx, s, f.MachineID)
	default:
		return true, fmt.Errorf("unknown request effect %q", f.Topic)
	}
}

func (s *Server) deliver(ctx context.Context, id string) (bool, error) {
	rec, err := s.loadFresh(ctx, id)
	if err != nil {
		return false, err
	}
	if rec.state != "pending" {
		return true, nil
	}
	if rec.run != "" {
		if rec.turn.Deadline == 0 {
			return false, nil
		}
		rec.conv = rec.turn.Conversation
	}
	action, _ := DurableActionKey(rec.action)
	if rec.turn.Introduction != "" && (s.deps.ProjectsAction == nil || !s.deps.ProjectsAction(action)) {
		rec.prompt = rec.turn.Introduction + "\n\n" + rec.prompt
	}
	cl, err := s.deps.ChannelClient(ctx)
	if err != nil {
		return false, err
	}
	_, err = cl.DeliverRequest(ctx, cv1.DeliverRequestReq{
		Request: rec.id, Owner: rec.owner, Kind: rec.kind,
		Prompt: rec.prompt, Options: rec.options, Deadline: rec.deadline.Unix(),
		Conversation: rec.conv, Channel: rec.channel, External: rec.external,
		Chat: rec.chat, Topic: rec.topic})
	if err != nil {
		switch herrors.CodeOf(err) {
		case herrors.CodeNotFound, herrors.CodeInvalid, herrors.CodeForbidden:
			// permanent: retrying cannot help — the request refuses
			// itself on its own deadline (sys.seam-onesided)
			s.l.Error(ctx, "request deliver refused", err)
			return true, nil
		}
		return false, fmt.Errorf("deliver request: %w", err)
	}
	return true, nil
}

func retract(ctx context.Context, s *Server, id string) (bool, error) {
	cl, err := s.deps.ChannelClient(ctx)
	if err != nil {
		return false, err
	}
	if _, err := cl.RetractRequest(ctx, cv1.RetractRequestReq{Request: id}); err != nil {
		return false, fmt.Errorf("retract request: %w", err)
	}
	return true, nil
}
