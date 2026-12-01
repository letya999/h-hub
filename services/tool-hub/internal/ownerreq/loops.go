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

// Loops runs the module's outbox executor and deadline sweeper.
// tool-hub is single-instance in v1.0 — no lease.
func (s *Server) Loops(ctx context.Context, l *log.L) {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	sweep := time.NewTicker(time.Second)
	defer sweep.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			pass := fsm.OutboxPass{Now: s.deps.Now, Kind: requestMachineKind, Limit: 32, Retry: time.Second}
			fsm.DispatchOutbox(ctx, s.db, pass, s.execEffect, l)
		case <-sweep.C:
			if _, err := s.m.Sweep(ctx, s.db, s.deps.Now(), 32, retractOnFinal); err != nil {
				l.Error(ctx, "request sweep", err)
			}
		}
	}
}

func (s *Server) execEffect(ctx context.Context, f fsm.OutEffect) (bool, error) {
	switch f.Topic {
	case "check-request-job":
		rec, err := s.loadFresh(ctx, f.MachineID)
		return rec.state != "pending", err
	case "deliver-request":
		return s.deliver(ctx, f.MachineID)
	case "retract-request":
		return s.retract(ctx, f.MachineID)
	case "apply-approved-action":
		return s.applyApprovedAction(ctx, f.MachineID)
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
	if rec.turn.Introduction != "" {
		rec.prompt = rec.turn.Introduction + "\n\n" + rec.prompt
	}
	cl, err := s.deps.ChannelClient(ctx)
	if err != nil {
		return false, err
	}
	res, err := cl.DeliverRequest(ctx, cv1.DeliverRequestReq{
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
	if err := s.setDelivery(ctx, id, res.Delivery); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Server) retract(ctx context.Context, id string) (bool, error) {
	cl, err := s.deps.ChannelClient(ctx)
	if err != nil {
		return false, err
	}
	if _, err := cl.RetractRequest(ctx, cv1.RetractRequestReq{Request: id}); err != nil {
		return false, fmt.Errorf("retract request: %w", err)
	}
	return true, nil
}
