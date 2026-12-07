package svc

import (
	"context"
	"fmt"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	tv1 "github.com/letya999/h-hub/contracts/task/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

func channelConversation(ctx context.Context, sub string, deps Deps, r tv1.ChannelConversationReq) (tv1.ChannelConversationResp, error) {
	nonce, err := randomID("conversation-")
	if err != nil {
		return tv1.ChannelConversationResp{}, err
	}
	issuer := &idv1.Client{T: idv1.HTTP{C: httpapi.NewClient(deps.IdentityURL, "")}}
	tok, err := issuer.IssueServiceToken(ctx, sub, "task-engine", nonce, deps.SelfKey)
	if err != nil {
		return tv1.ChannelConversationResp{}, fmt.Errorf("task service token: %w", err)
	}
	task := &tv1.Client{T: tv1.HTTP{C: httpapi.NewClient(deps.TaskURL, tok.Token)}}
	out, err := task.ChannelConversation(ctx, r)
	if err != nil {
		return out, fmt.Errorf("channel conversation: %w", err)
	}
	return out, nil
}

func conversationAddress(r inputRow) tv1.ChannelConversationReq {
	if r.channel == "telegram" {
		return tv1.ChannelConversationReq{Channel: r.channel, Peer: r.chat, Topic: r.topic}
	}
	return tv1.ChannelConversationReq{Channel: r.channel, Peer: r.external}
}
