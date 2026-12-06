//go:build hhubdb

package svc

import (
	"crypto/rand"
	"database/sql"
	"strings"
	"testing"
	"time"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/store"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestReviewedBuildReservesSlotBeforeSlowBuild(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-attempt.resumable")
	ctx, db := toolDB(t)
	now := time.Now().UTC()
	s := &Server{db: db, deps: Deps{Now: func() time.Time { return now }}}
	action := ownerreq.ApprovedAction{Request: "req-slow-build", Owner: "owner", Space: rand.Text(), AcceptedAt: now}
	review := thv1.ConnectorReview{Target: "slow", Recipe: thv1.Recipe{Registry: "package", Name: "slow", Version: "1",
		Packaging: thv1.RecipePackaging{Kind: "git", Build: &wv1.PackageLock{URL: "https://fixture.example/source"}}}}
	approved := review
	var slot string
	image := "hhub-package:sha256-" + strings.Repeat("7", 64)
	built, err := reserveReviewedBuild(ctx, s, action, &review, func(wv1.PackageLock) (string, error) {
		conn, err := connectorSlot(ctx, db, action.Owner, action.Space, review.Target)
		if err != nil || conn.state != "pending" || conn.request != action.Request {
			t.Fatalf("build started without a reserved slot: %v", err)
		}
		slot = conn.id
		attempt, err := latestConnectorAttempt(ctx, db, slot)
		if err != nil || attempt.stage != "building" || attempt.digest != approved.Recipe.ContentDigest() {
			t.Fatalf("build started without a persisted approved revision: %+v (%v)", attempt, err)
		}
		now = now.Add(90 * time.Second)
		return image, nil
	})
	if err != nil || built.id != slot {
		t.Fatalf("slow build lost its reservation: %v", err)
	}
	replayed, err := reserveReviewedBuild(ctx, s, action, &approved, func(wv1.PackageLock) (string, error) {
		t.Fatal("replayed approval rebuilt an already pinned image")
		return "", nil
	})
	if err != nil || replayed.id != slot || replayed.attempt.id != built.attempt.id || replayed.attempt.stage != "built" ||
		approved.Recipe.Packaging.Image != image || approved.Recipe.Digest != review.Recipe.Digest {
		t.Fatalf("replayed approval lost its pinned build: %v", err)
	}
}

func TestConnectorAttemptExpiryReleasesReservedSlot(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-attempt.resumable")
	ctx, db := toolDB(t)
	now := time.Now()
	s := &Server{db: db, deps: Deps{Now: func() time.Time { return now }}}
	action := ownerreq.ApprovedAction{Request: rand.Text(), Owner: "owner", Space: rand.Text(), AcceptedAt: now, Deadline: now.Add(time.Minute)}
	review := thv1.ConnectorReview{Target: "expire", Recipe: thv1.Recipe{Registry: "remote", Name: "expire", Version: "1"}}
	conn, err := reserveReviewedBuild(ctx, s, action, &review, nil)
	if err != nil || conn.attempt.stage != "built" {
		t.Fatalf("reserve approved attempt: %+v %v", conn.attempt, err)
	}
	now = action.Deadline.Add(time.Second)
	moved, err := attemptMachine.SweepRow(ctx, db, conn.attempt.key(), now, expireConnectorAttempt)
	if err != nil || !moved {
		t.Fatalf("expire approved attempt: %v %v", moved, err)
	}
	a, err := latestConnectorAttempt(ctx, db, conn.id)
	if err != nil || a.stage != "expired" {
		t.Fatalf("expired attempt was not recorded: %+v %v", a, err)
	}
	_, err = connectorSlot(ctx, db, action.Owner, action.Space, review.Target)
	testkit.Deny(t, "adr.connector-attempt.resumable", herrors.CodeOf(err) == herrors.CodeNotFound)
	_, err = retryConnectorAttempt(ctx, s, conn.id, a.id)
	testkit.Deny(t, "adr.connector-attempt.resumable", herrors.CodeOf(err) == herrors.CodeStale)
}

func TestConnectorStagesPersistDistinctDeadlines(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	for stage, minutes := range map[string]int{"approved": 2, "slot-reserved": 2, "building": 6,
		"built": 2, "form-open": 4, "verifying": 2, "awaiting-review": 3} {
		a, err := store.Transaction(ctx, db, func(tx *sql.Tx) (connectorAttempt, error) {
			return insertConnectorAttempt(ctx, tx, connectorAttempt{approval: rand.Text(), digest: "recipe", stage: stage,
				expires: now.Add(10 * time.Minute)}, now)
		})
		if err != nil {
			t.Fatal(err)
		}
		got, err := scanAttempt(db.QueryRowContext(ctx, attemptSelect+" WHERE a.id=$1", a.id))
		want := now.Add(time.Duration(minutes) * time.Minute)
		if err != nil || got.stage != stage || !got.deadline.Equal(want) {
			t.Fatalf("stage %s deadline = %v, want %v: %v", stage, got.deadline, want, err)
		}
	}
}

func TestNewApprovalSupersedesOnlyItsSlotAttempt(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-attempt.resumable")
	ctx, db := toolDB(t)
	now := time.Now()
	s := &Server{db: db, deps: Deps{Now: func() time.Time { return now }}}
	action := ownerreq.ApprovedAction{Request: rand.Text(), Owner: "owner", Space: rand.Text(), AcceptedAt: now}
	review := thv1.ConnectorReview{Target: "review", Recipe: thv1.Recipe{Registry: "remote", Name: "review", Version: "1"}}
	conn, err := reserveReviewedBuild(ctx, s, action, &review, nil)
	if err != nil {
		t.Fatal(err)
	}
	other, err := createConnector(ctx, db, connectorMachine(), connectorCreate{
		owner: action.Owner, space: action.Space, target: "other", key: "test:other@1", request: rand.Text(), now: now})
	if err != nil {
		t.Fatal(err)
	}
	action.Request, review.Prior = rand.Text(), conn.request
	next, err := reserveReviewedBuild(ctx, s, action, &review, nil)
	if err != nil || next.id != conn.id || next.attempt.id == conn.attempt.id {
		t.Fatalf("follow-up reused the old attempt or lost the slot: %+v %v", next.attempt, err)
	}
	superseded, err := startConnectorAttempt(ctx, s, ownerreq.ApprovedAction{Request: conn.request, AcceptedAt: now}, review.Recipe.ContentDigest())
	if err != nil || superseded.stage != "cancelled" {
		t.Fatalf("superseded request still awaits action: %+v %v", superseded, err)
	}
	latest, err := connectorByID(ctx, db, other.id)
	if err != nil || latest.state != "pending" {
		t.Fatalf("follow-up affected another slot: %v", err)
	}
}
