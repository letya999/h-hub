//go:build hhubdb

package svc

import (
	"crypto/rand"
	"strings"
	"testing"
	"time"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
)

func TestReviewedBuildReservesSlotBeforeSlowBuild(t *testing.T) {
	t.Parallel()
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
	if err != nil || replayed.id != slot || approved.Recipe.Packaging.Image != image || approved.Recipe.Digest != review.Recipe.Digest {
		t.Fatalf("replayed approval lost its pinned build: %v", err)
	}
}
