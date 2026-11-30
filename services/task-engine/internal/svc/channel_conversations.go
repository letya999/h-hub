package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	tv1 "github.com/letya999/h-hub/contracts/task/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func (s *Server) channelConversation(ctx context.Context, r tv1.ChannelConversationReq) (tv1.ChannelConversationResp, error) {
	if r.Conversation != "" {
		if r != (tv1.ChannelConversationReq{Conversation: r.Conversation}) {
			return tv1.ChannelConversationResp{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		return s.findChannelConversation(ctx, r.Conversation)
	}
	if r.Peer == "" || (r.Channel != "telegram" && (r.Channel != "mock" || r.Topic != "")) {
		return tv1.ChannelConversationResp{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return s.resolveChannelConversation(ctx, r)
}

func (s *Server) resolveChannelConversation(ctx context.Context, r tv1.ChannelConversationReq) (tv1.ChannelConversationResp, error) {
	out := tv1.ChannelConversationResp{Channel: r.Channel, Peer: r.Peer, Topic: r.Topic}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, fmt.Errorf("begin conversation binding: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // transaction closed by commit
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext($1),hashtext($2))", r.Channel, r.Peer+"/"+r.Topic); err != nil {
		return out, fmt.Errorf("lock channel address: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO channel_conversations(channel,peer,topic,conversation)
		SELECT $1,$2,$3,$4 WHERE $5 OR NOT EXISTS (
			SELECT 1 FROM channel_conversations WHERE channel=$1 AND peer=$2 AND topic=$3
		) ON CONFLICT(channel,peer,topic,conversation) DO NOTHING`,
		r.Channel, r.Peer, r.Topic, conversationID(r), r.Update != ""); err != nil {
		return out, fmt.Errorf("record channel conversation: %w", err)
	}
	err = tx.QueryRowContext(ctx, `SELECT conversation FROM channel_conversations
		WHERE channel=$1 AND peer=$2 AND topic=$3 ORDER BY ordinal DESC LIMIT 1`,
		r.Channel, r.Peer, r.Topic).Scan(&out.Conversation)
	if err != nil {
		return out, fmt.Errorf("read channel conversation: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return out, fmt.Errorf("commit channel conversation: %w", err)
	}
	return out, nil
}

func conversationID(r tv1.ChannelConversationReq) string {
	switch {
	case r.Update != "":
		return "conv-" + r.Update
	case r.Channel == "telegram":
		return "tg-" + r.Peer + "-" + r.Topic
	default:
		return "mock-" + r.Peer
	}
}

func (s *Server) findChannelConversation(ctx context.Context, id string) (tv1.ChannelConversationResp, error) {
	out := tv1.ChannelConversationResp{Conversation: id}
	err := s.db.QueryRowContext(ctx, `SELECT active.channel,active.peer,active.topic
		FROM channel_conversations active WHERE active.conversation=$1 AND NOT EXISTS (
			SELECT 1 FROM channel_conversations next WHERE next.channel=active.channel AND
			next.peer=active.peer AND next.topic=active.topic AND next.ordinal>active.ordinal
		) ORDER BY active.ordinal DESC LIMIT 1`, id).Scan(&out.Channel, &out.Peer, &out.Topic)
	if errors.Is(err, sql.ErrNoRows) {
		return out, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if err != nil {
		return out, fmt.Errorf("resolve conversation address: %w", err)
	}
	return out, nil
}
