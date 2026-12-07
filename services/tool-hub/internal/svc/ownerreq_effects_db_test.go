//go:build hhubdb

package svc

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	orv1 "github.com/letya999/h-hub/contracts/ownerreq/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	"github.com/letya999/h-hub/shared/log"
)

func TestApprovedEffectsAreIndependentAndStopRetrying(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	started := make(chan struct{})
	var retries atomic.Int32
	dispatch := func(work context.Context, a ownerreq.ApprovedAction) (string, error) {
		switch a.Key {
		case "slow":
			close(started)
			<-work.Done()
			return "", work.Err()
		case "failed":
			retries.Add(1)
			return "", errors.New("executor could not complete")
		default:
			return "channel.connector-ready", nil
		}
	}
	s := runApprovedEffects(t, ctx, db, dispatch)
	slow := approveEffect(t, ctx, s, "slow")
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("the slow effect was never claimed")
	}
	var approval [3072]byte
	if _, err := rand.Read(approval[:]); err != nil {
		t.Fatal(err)
	}
	fast := approveEffect(t, ctx, s, base64.RawStdEncoding.EncodeToString(approval[:]))
	failed := approveEffect(t, ctx, s, "failed")
	waitApprovedEffect(t, ctx, db, fast, "answered", 1)
	waitApprovedEffect(t, ctx, db, failed, "failed", 3)
	if retries.Load() != 3 {
		t.Fatalf("executor calls=%d, want exactly 3", retries.Load())
	}
	var state string
	if err := db.QueryRowContext(ctx, `SELECT state FROM fsm.machines WHERE kind='owner_request' AND id=$1`, slow).Scan(&state); err != nil || state != "applying" {
		t.Fatalf("the other effects did not finish independently: slow=%s %v", state, err)
	}
}

func runApprovedEffects(t *testing.T, ctx context.Context, db *sql.DB, run func(context.Context, ownerreq.ApprovedAction) (string, error)) *ownerreq.Server {
	t.Helper()
	logger := log.New("tool-hub", io.Discard)
	s := ownerreq.New(db, ownerreq.Deps{
		Now: time.Now, Mode: &flipMode{mode: "ask"}, ApprovedAction: run,
		ResolveOwner: func(context.Context, string, string) (string, error) { return "alice", nil },
		ChannelClient: func(context.Context) (*cv1.Client, error) {
			return nil, errors.New("delivery excluded from the approved-effect fixture")
		},
	}, logger)
	go s.Loops(ctx, logger)
	return s
}

func approveEffect(t *testing.T, ctx context.Context, s *ownerreq.Server, key string) string {
	t.Helper()
	request, err := ownerreq.ApproveHumanAction(s, ctx, idv1.RunClaims{Owner: "alice", Space: "space", Job: "job-" + key[:min(len(key), 32)]},
		ownerreq.ActionProposal{Key: key, Prompt: "Approve operation", Durable: true})
	if err != nil {
		t.Fatal(err)
	}
	answer, err := s.Handlers().AnswerRequest(ctx, orv1.AnswerReq{
		Request: request.Request, Channel: "mock", External: "alice", Answer: "yes",
	})
	if err != nil || answer.State != "applying" {
		t.Fatalf("approve %s: state=%s %v", key, answer.State, err)
	}
	return request.Request
}

func waitApprovedEffect(t *testing.T, ctx context.Context, db *sql.DB, id, want string, wantAttempts int) {
	t.Helper()
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	for {
		var state string
		var attempts int
		var done bool
		err := db.QueryRowContext(ctx, `SELECT m.state,o.attempts,o.done_at IS NOT NULL
			FROM fsm.machines m JOIN fsm.outbox o ON o.kind=m.kind AND o.machine_id=m.id
			WHERE m.kind='owner_request' AND m.id=$1 AND o.topic='apply-approved-action'`, id).Scan(&state, &attempts, &done)
		if err != nil {
			t.Fatal(err)
		}
		if state == want && done && attempts == wantAttempts {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("effect %s: %s after %d attempts, done=%v, want %s after %d", id, state, attempts, done, want, wantAttempts)
		case <-tick.C:
		}
	}
}
