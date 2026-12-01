//go:build hhubdb

package svc

import (
	"context"
	"crypto/rand"
	"database/sql"
	"testing"
	"time"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
)

type connectorApprovalMode struct{}

func (connectorApprovalMode) ApprovalsMode(context.Context, string) (string, error) {
	return "ask", nil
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
	moved, err := m.SweepRow(ctx, db, first.id, now.Add(6*time.Minute), connectorDeadlineHook)
	if err != nil || !moved {
		t.Fatalf("expire pending connector: moved=%v, err=%v", moved, err)
	}
	in.now = now.Add(6 * time.Minute)
	if _, err := createConnector(ctx, db, m, in); err != nil {
		t.Fatalf("reserve the target again: %v", err)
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
	if err := queueConnectorDelete(ctx, &Server{db: db}, conn.id); err != nil {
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
