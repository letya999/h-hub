//go:build hhubdb

package svc

import (
	"testing"

	tv1 "github.com/letya999/h-hub/contracts/task/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestChannelConversationPreservesBindingAndRotationOrder(t *testing.T) {
	t.Parallel()
	s, db, _, _ := waitingFixture(t)
	ctx := t.Context()
	const original = "conv-retained"
	if _, err := db.ExecContext(ctx, `INSERT INTO channel_conversations(channel,peer,topic,conversation)
		VALUES ('telegram','42','threads/9',$1)`, original); err != nil {
		t.Fatal(err)
	}
	address := tv1.ChannelConversationReq{Channel: "telegram", Peer: "42", Topic: "threads/9"}
	check := func(req tv1.ChannelConversationReq, expected string) {
		t.Helper()
		out, err := s.channelConversation(ctx, req)
		if err != nil || out.Conversation != expected || out.Peer != address.Peer || out.Topic != address.Topic {
			t.Fatalf("conversation for %+v = %+v, err=%v", req, out, err)
		}
	}
	check(address, original)
	check(tv1.ChannelConversationReq{Conversation: original}, original)
	address.Update = "first"
	check(address, "conv-first")
	address.Update = "second"
	check(address, "conv-second")
	address.Update = "first"
	check(address, "conv-second")
	if _, err := s.channelConversation(ctx, tv1.ChannelConversationReq{Conversation: original}); herrors.CodeOf(err) != herrors.CodeNotFound {
		t.Fatalf("previous route remained active: %v", err)
	}
}
