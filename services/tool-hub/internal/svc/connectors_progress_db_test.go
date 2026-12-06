//go:build hhubdb

package svc

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	orv1 "github.com/letya999/h-hub/contracts/ownerreq/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestConnectorLaunchRetryRetainsTheVerifiedBinding(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-attempt.resumable")
	ctx, db := toolDB(t)
	s := &Server{db: db, deps: Deps{Now: time.Now}}
	access := &ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: "https://fixture.example/mcp"},
		ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "key"}}}
	recipe := thv1.Recipe{Registry: "remote", Name: "fixture", Version: "1", Transport: "streamable-http",
		Packaging:    thv1.RecipePackaging{Kind: "remote", Endpoint: access.RemoteEndpoint},
		Requirements: []thv1.RecipeRequirement{thv1.HTTPRequirement(access, "")}}
	draft, err := json.Marshal(recipe)
	if err != nil {
		t.Fatal(err)
	}
	claims := idv1.RunClaims{Owner: "owner", Space: rand.Text(), Job: "job", Run: "run"}
	requests := connectorReviewRequests(db, claims.Owner)
	request := stageConnectorReview(t, requests, claims, thv1.ConnectorReview{Recipe: recipe, Target: "fixture"})
	if _, err := requests.Handlers().AnswerRequest(ctx, orv1.AnswerReq{Request: request, Channel: "mock", External: claims.Owner, Answer: "yes"}); err != nil {
		t.Fatal(err)
	}
	conn, err := createConnector(ctx, db, connectorMachine(), connectorCreate{owner: claims.Owner, space: claims.Space,
		target: "fixture", key: recipe.Ref(), request: request, credentialScope: access.Scope(), fields: "key", draft: draft, now: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	a, err := startConnectorAttempt(ctx, s, ownerreq.ApprovedAction{Request: request, AcceptedAt: time.Now()}, recipe.ContentDigest())
	if err != nil {
		t.Fatal(err)
	}
	if err := reserveAttemptSlot(ctx, s, &a, conn.id); err != nil {
		t.Fatal(err)
	}
	for _, step := range []attemptStep{{event: "build", next: "building"}, {event: "built", next: "built"}, {event: "verify", next: "verifying"}} {
		if err := stepConnectorAttempt(ctx, s, &a, step); err != nil {
			t.Fatal(err)
		}
	}
	if err := pauseFailedAttempt(ctx, s, &a); !errors.Is(err, ownerreq.ErrAwaitingExternalInput) {
		t.Fatal(err)
	}
	req := cv1.FormProgressReq{Binding: connectorBinding(conn), Retry: true, Revision: a.id}
	foreign := req
	foreign.Binding.Owner = "another-owner"
	if _, err := connectorProgress(ctx, s, foreign); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("foreign owner could retry a launch: %v", err)
	}
	if result, err := connectorProgress(ctx, s, req); err != nil || result.State != "pending" ||
		result.Attempt == nil || result.Attempt.Revision <= a.id || result.Attempt.State != "verifying" ||
		result.Attempt.ExpiresAt > a.expires.Unix() {
		t.Fatalf("verified user could not retry a launch: %+v %v", result, err)
	}
	if _, err := connectorProgress(ctx, s, req); herrors.CodeOf(err) != herrors.CodeStale {
		t.Fatalf("two retries advanced the attempt: %v", err)
	}
	latest, err := connectorByID(ctx, db, conn.id)
	if err != nil || connectorBinding(latest) != req.Binding {
		t.Fatalf("retry changed the verified binding: %v", err)
	}
	conn.attempt = a
	latest.attempt, err = latestConnectorAttempt(ctx, db, conn.id)
	if err != nil || latest.probeKey() == conn.probeKey() {
		t.Fatalf("retry reused the failed launch key: %v", err)
	}
	assertLiveCatalogRetry(t, s, latest)
}

func assertLiveCatalogRetry(t *testing.T, s *Server, conn connectorRow) {
	t.Helper()
	ctx := t.Context()
	if err := store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error {
		return connectorMachine().Transition(ctx, tx, fsm.Request{ID: conn.id, Event: "activate", Actor: "probe"}, nil)
	}); err != nil {
		t.Fatal(err)
	}
	if err := pauseFailedAttempt(ctx, s, &conn.attempt); !errors.Is(err, ownerreq.ErrAwaitingExternalInput) {
		t.Fatal(err)
	}
	live, err := connectorByID(ctx, s.db, conn.id)
	if err != nil || live.state != "live" {
		t.Fatalf("catalog refresh fixture has no live connection: %v", err)
	}
	edit := thv1.ConnectorEdit{ID: conn.id, Prior: live.request, Revision: conn.attempt.id, Action: "retry"}
	if outcome, err := retryApprovedConnector(ctx, s, live, edit); err != nil || outcome != "channel.connector-retrying" {
		t.Fatalf("owner could not retry the live catalog: %s, %v", outcome, err)
	}
	var pending int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM fsm.outbox
		WHERE machine_id=$1 AND topic=$2 AND done_at IS NULL`, conn.id, connectorCatalogTopic).Scan(&pending); err != nil || pending != 1 {
		t.Fatalf("live retry queued %d catalog refresh effects: %v", pending, err)
	}
}
