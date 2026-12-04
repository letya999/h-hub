//go:build hhubdb

package svc

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	orv1 "github.com/letya999/h-hub/contracts/ownerreq/v1"
	tv1 "github.com/letya999/h-hub/contracts/task/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/store"
)

func TestConnectorOAuthScopeRequiresExactApproval(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	s := &Server{db: db, deps: Deps{Now: time.Now}}
	profile := ev1.RemoteOAuth{Resource: "https://fixture.example/mcp", Issuer: "https://fixture.example",
		Scopes: []string{"read"}}
	recipe := thv1.Recipe{Registry: "remote", Name: "proof", Version: "1", Transport: "streamable-http",
		Packaging: thv1.RecipePackaging{Kind: "remote", Endpoint: profile.Resource}}
	raw, err := json.Marshal(recipe)
	if err != nil {
		t.Fatal(err)
	}
	c, err := createConnector(ctx, db, connectorMachine(), connectorCreate{
		owner: "oauth-test", space: rand.Text(), target: "access", key: recipe.Ref(), request: "req-discovery-01", draft: raw, now: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	recipe.SetOAuth(&profile)
	staged, err := json.Marshal(recipe)
	if err != nil {
		t.Fatal(err)
	}
	if err := recordConnectorOAuth(ctx, s, c, staged, ""); err != nil {
		t.Fatal(err)
	}
	latest, err := connectorByID(ctx, db, c.id)
	if err != nil || latest.credentialScope != "" || editAllowed(latest, "resend") {
		t.Fatalf("metadata discovery granted access: %v", err)
	}
	review := thv1.ConnectorReview{Prior: c.request, Recipe: recipe}
	wrong := profile
	wrong.Scopes = []string{"write"}
	review.Recipe.SetOAuth(&wrong)
	if _, err := authorizeConnectorOAuth(ctx, s, latest, review); herrors.CodeOf(err) != herrors.CodeStale {
		t.Fatalf("changed access scope was accepted: %v", err)
	}
	review.Recipe.SetOAuth(&profile)
	authorized, err := authorizeConnectorOAuth(ctx, s, latest, review)
	if err != nil || authorized.credentialScope != profile.Scope() || !editAllowed(authorized, "resend") {
		t.Fatalf("reviewed scope could not open a form: %v", err)
	}
}

type connectorApprovalMode struct{}

func (connectorApprovalMode) ApprovalsMode(context.Context, string) (string, error) {
	return "ask", nil
}

func TestConnectorListShowsCurrentSlot(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	s := &Server{db: db}
	in := connectorCreate{owner: "owner", space: rand.Text(), target: "clock", key: "operator:clock@1", request: "first", now: time.Now()}
	first, err := createConnector(ctx, db, connectorMachine(), in)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ExecTransaction(ctx, db, func(tx *sql.Tx) error { return failConnector(ctx, tx, first) }); err != nil {
		t.Fatal(err)
	}
	in.request = "second"
	second, err := createConnector(ctx, db, connectorMachine(), in)
	if err != nil {
		t.Fatal(err)
	}
	current, err := connectorList(ctx, s, in.owner, in.space, false)
	if err != nil || len(current) != 1 || current[0].ID != second.id {
		t.Fatalf("expected only the current slot, got %+v (%v)", current, err)
	}
	history, err := connectorList(ctx, s, in.owner, in.space, true)
	if err != nil || len(history) != 2 {
		t.Fatalf("expected both attempts in history, got %+v (%v)", history, err)
	}
	if err := persistConnectorActivation(ctx, s, connectorActivation{ID: second.id, Request: second.request}); err != nil {
		t.Fatal(err)
	}
	call := toolCall{key: "old-call", name: "conn_clock_read", admission: admission{
		claims: idv1.RunClaims{Owner: in.owner, Space: in.space},
		ts:     toolset{Tools: []toolDef{{Name: "conn_clock_read", Target: in.target, Actual: "read", ConnectorID: first.id}}}}}
	if _, err := callProjectedConnector(ctx, s, call); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("stale admission could reach the replacement connector: %v", err)
	}
}

func TestConnectorHistoryRetentionKeepsUnfinishedWork(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	now := time.Now()
	in := connectorCreate{owner: "owner", space: rand.Text(), target: "clock", key: "operator:clock@1", now: now}
	for _, authPending := range []bool{false, true} {
		if authPending {
			in.credentialScope = "credential-scope"
		}
		conn, err := createConnector(ctx, db, connectorMachine(), in)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.ExecTransaction(ctx, db, func(tx *sql.Tx) error { return failConnector(ctx, tx, conn) }); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `UPDATE fsm.machines SET updated_at=$2 WHERE kind='connector' AND id=$1`, conn.id, now.Add(-31*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
		if err := pruneConnectorHistory(ctx, db, now.Add(-30*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
		_, err = connectorByID(ctx, db, conn.id)
		if authPending && err != nil || !authPending && herrors.CodeOf(err) != herrors.CodeNotFound {
			t.Fatalf("unexpected history retention with cleanup pending=%v: %v", authPending, err)
		}
	}
}

func TestConnectorTargetHasOnePendingApproval(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	s := ownerreq.New(db, ownerreq.Deps{Now: time.Now, Mode: connectorApprovalMode{}}, nil)
	claims := idv1.RunClaims{Owner: "owner", Space: rand.Text(), Job: "job", Run: "run"}
	proposal := ownerreq.ActionProposal{Group: "connector:clock:", Key: "first", Prompt: "Connect the clock?"}
	first, err := ownerreq.ApproveHumanAction(s, ctx, claims, proposal)
	if err != nil || first.State != "pending" || first.Request == "" {
		t.Fatalf("first approval: %+v (%v)", first, err)
	}
	repeated, err := ownerreq.ApproveHumanAction(s, ctx, claims, proposal)
	if err != nil || repeated != first {
		t.Fatalf("repeated approval: %+v, want %+v (%v)", repeated, first, err)
	}
	proposal.Key = "other"
	if _, err := ownerreq.ApproveHumanAction(s, ctx, claims, proposal); herrors.CodeOf(err) != herrors.CodeConflict {
		t.Fatalf("competing approval: %v", err)
	}
	recordYesApproval(t, db, first.Request)
	rival := claims
	rival.Job = "other-job"
	if _, err := ownerreq.ApproveHumanAction(s, ctx, rival, proposal); herrors.CodeOf(err) != herrors.CodeConflict {
		t.Fatalf("competing job displaced the answered approval: %v", err)
	}
	proposal.Key = "first"
	accepted, err := ownerreq.ApproveHumanAction(s, ctx, claims, proposal)
	if err != nil || accepted.State != "" || accepted.Request != "" {
		t.Fatalf("answered approval was not consumed: %+v (%v)", accepted, err)
	}
}

func TestConnectorApprovalBindsRecipeAndInventory(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	claims := idv1.RunClaims{Owner: "owner", Space: rand.Text(), Job: "job", Run: "run"}
	requests := connectorReviewRequests(db, claims.Owner)
	review := thv1.ConnectorReview{Target: "clock", Passport: "current",
		Recipe: thv1.Recipe{Registry: "toolhive", Name: "clock", Version: "1", Transport: "stdio",
			Packaging: thv1.RecipePackaging{Kind: "oci", Image: "image@first"}, Inventory: thv1.RecipeInventory{Digest: "tools-first"}}}
	first := stageConnectorReview(t, requests, claims, review)
	if again := stageConnectorReview(t, requests, claims, review); again != first {
		t.Fatalf("same review created a different request: %q, want %q", again, first)
	}
	review.Recipe.Inventory.Digest = "tools-changed"
	assertCompetingConnectorReview(t, requests, claims, review)
	review.Recipe.Packaging.Image = "image@changed"
	answer, err := requests.Handlers().AnswerRequest(ctx, orv1.AnswerReq{
		Request: first, Channel: "mock", External: "owner", Answer: "yes",
	})
	if err != nil || answer.State != "applying" {
		t.Fatalf("durable approval did not start: %+v %v", answer, err)
	}
	rival := claims
	rival.Job = "other-job"
	assertCompetingConnectorReview(t, requests, rival, review)
	s := &Server{db: db, deps: Deps{Now: time.Now}}
	if _, err := connectorSlot(ctx, s.db, claims.Owner, claims.Space, review.Target); herrors.CodeOf(err) != herrors.CodeNotFound {
		t.Fatalf("preview created a runnable connector: %v", err)
	}
}

func connectorReviewRequests(db *sql.DB, owner string) *ownerreq.Server {
	return ownerreq.New(db, ownerreq.Deps{Now: time.Now, Mode: connectorApprovalMode{},
		ResolveOwner: func(context.Context, string, string) (string, error) { return owner, nil },
		RequestTurn: func(context.Context, tv1.RequestTurnReq) (tv1.RequestTurnResp, error) {
			return tv1.RequestTurnResp{Deadline: time.Now().Add(time.Minute).Unix()}, nil
		},
	}, nil)
}

func assertCompetingConnectorReview(t *testing.T, requests *ownerreq.Server, claims idv1.RunClaims, review thv1.ConnectorReview) {
	t.Helper()
	proposal, err := externalProposal(locale.RU, review)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ownerreq.ApproveHumanAction(requests, t.Context(), claims, proposal); herrors.CodeOf(err) != herrors.CodeConflict {
		t.Fatalf("another recipe displaced the current review: %v", err)
	}
}

func stageConnectorReview(t *testing.T, requests *ownerreq.Server, claims idv1.RunClaims, review thv1.ConnectorReview) string {
	t.Helper()
	proposal, err := externalProposal(locale.RU, review)
	if err != nil {
		t.Fatal(err)
	}
	out, err := ownerreq.ApproveHumanAction(requests, t.Context(), claims, proposal)
	if err != nil || out.State != "pending" || out.Request == "" {
		t.Fatalf("stage connector review: %+v, %v", out, err)
	}
	return out.Request
}

func recordYesApproval(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	ctx := t.Context()
	m, err := fsm.New(fsm.Spec{Kind: "owner_request", LongLived: []string{"pending"}, Final: []string{"answered"},
		Edges: []fsm.Edge{{From: "pending", Event: "answer", To: "answered"}}})
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	if err := m.Transition(ctx, tx, fsm.Request{ID: id, Event: "answer", Actor: "owner"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE owner_requests SET answer='yes', answered_by='owner' WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestExpiredConnectorReleasesOnboardingSlot(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	m := connectorMachine()
	now := time.Now().UTC()
	in := connectorCreate{owner: "owner", space: "space", target: "clock", key: "recipe", now: now}
	first, err := createConnector(ctx, db, m, in)
	if err != nil {
		t.Fatal(err)
	}
	moved, err := m.SweepRow(ctx, db, first.id, now.Add(21*time.Minute), connectorDeadlineHook)
	if err != nil || !moved {
		t.Fatalf("expire pending connector: moved=%v, err=%v", moved, err)
	}
	in.now = now.Add(21 * time.Minute)
	if _, err := createConnector(ctx, db, m, in); err != nil {
		t.Fatalf("reserve the target again: %v", err)
	}
}

func TestConnectorDeletionKeepsSlotUntilVerified(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	s := &Server{db: db, deps: Deps{Now: time.Now}}
	m := connectorMachine()
	in := connectorCreate{owner: "owner", space: "space", target: "clock", key: "recipe", now: time.Now()}
	conn, err := createConnector(ctx, db, m, in)
	if err != nil {
		t.Fatal(err)
	}
	if err := queueConnectorDelete(ctx, s, conn, "current"); err != nil {
		t.Fatal(err)
	}
	if _, err := createConnector(ctx, db, m, in); herrors.CodeOf(err) != herrors.CodeConflict {
		t.Fatalf("same target was available before verified deletion: %v", err)
	}
	if err := completeConnectorZero(ctx, s, conn); err != nil {
		t.Fatal(err)
	}
	if _, err := createConnector(ctx, db, m, in); err != nil {
		t.Fatalf("same target was unavailable after verified deletion: %v", err)
	}
}

func TestConnectorCredentialSwitchFencesStaleForms(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	s := &Server{db: db, deps: Deps{Now: time.Now}}
	row, err := createConnector(ctx, db, connectorMachine(), connectorCreate{
		owner: "owner", space: "space", target: "fixture", key: "recipe", request: "request-old", now: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := switchConnectorCredential(ctx, s, row, "request-new", "reissue"); err != nil {
		t.Fatal(err)
	}
	if err := switchConnectorCredential(ctx, s, row, "request-stale", "reissue"); herrors.CodeOf(err) != herrors.CodeStale {
		t.Fatalf("previous version overwrote the new one: %v", err)
	}
	current, err := connectorByID(ctx, db, row.id)
	if err != nil || current.request != "request-new" || current.state != "pending" {
		t.Fatalf("form replacement changed the connection or lost the request: %+v %v", current, err)
	}
	var retired int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM fsm.outbox
		WHERE machine_id=$1 AND topic=$2 AND payload=convert_to($3,'UTF8')`,
		row.id, connectorRetireAccess, row.request).Scan(&retired); err != nil || retired != 1 {
		t.Fatalf("replacement did not queue exactly one cleanup of the old form: %d %v", retired, err)
	}
}

func TestConnectorCleanupDeadlineRequeuesFinalizer(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	m := connectorMachine()
	now := time.Now().UTC()
	in := connectorCreate{owner: "owner", space: "space", target: "clock", key: "recipe", now: now}
	conn, err := createConnector(ctx, db, m, in)
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := connectorByID(ctx, db, conn.id)
	if err != nil || len(persisted.schemas) != 0 {
		t.Fatalf("connector without saved input schemas should be readable: %v", err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	if err := m.Transition(ctx, tx, fsm.Request{ID: conn.id, Event: "activate", Actor: "owner"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := queueConnectorDelete(ctx, &Server{db: db}, conn, "current"); err != nil {
		t.Fatal(err)
	}
	later := now.Add(2 * time.Minute)
	moved, err := m.SweepRow(ctx, db, conn.id, later, connectorDeadlineHook)
	if err != nil || !moved {
		t.Fatalf("recheck cleanup: moved=%v, err=%v", moved, err)
	}
	var effects int
	err = db.QueryRowContext(ctx, `SELECT count(*) FROM fsm.outbox
		WHERE kind='connector' AND machine_id=$1 AND topic='connector-finalize' AND payload=$2`,
		conn.id, []byte(conn.id)).Scan(&effects)
	if err != nil || effects != 2 {
		t.Fatalf("cleanup effects = %d, err=%v", effects, err)
	}
}
