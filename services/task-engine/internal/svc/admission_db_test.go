//go:build hhubdb

package svc

import (
	"context"
	"testing"
	"time"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	tv1 "github.com/letya999/h-hub/contracts/task/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
	"github.com/letya999/h-hub/shared/testkit"
)

func admissionFixture(t *testing.T) (*Server, context.Context) {
	t.Helper()
	ctx := context.Background()
	db, _ := testkit.TempSchema(t, ctx, "pgx", testkit.DSN())
	if err := fsm.EnsureSchema(ctx, db, "fsm"); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx, db, Migrations(), "migrations"); err != nil {
		t.Fatal(err)
	}
	return New("task-engine", db, Deps{Now: time.Now}), ctx
}

func addLiveJobs(t *testing.T, s *Server, ctx context.Context, owner string, n int) {
	t.Helper()
	for i := range n {
		id := newID("job")
		if err := addJobMachine(s, ctx, id, owner, i+1, "queued"); err != nil {
			t.Fatal(err)
		}
	}
}

func addJobMachine(s *Server, ctx context.Context, id, owner string, seq int, state string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // best-effort close
	if _, err = tx.ExecContext(ctx, `INSERT INTO jobs
		(id,owner,space,conversation,input,idem,conv_seq) VALUES($1,$2,'s','c','x',$1,$3)`, id, owner, seq); err != nil {
		return err
	}
	if err = s.jobM.Create(ctx, tx, clock{s.deps.Now}, fsm.CreateReq{ID: id, Initial: state, Actor: "test"}); err != nil {
		return err
	}
	return tx.Commit()
}

func addMachine(s *Server, ctx context.Context, id, state string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // best-effort close
	if err = s.jobM.Create(ctx, tx, clock{s.deps.Now}, fsm.CreateReq{ID: id, Initial: state, Actor: "test"}); err != nil {
		return err
	}
	return tx.Commit()
}

func TestOwnerAdmissionCeiling(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "sys.task-admission-owner-ceiling")
	s, ctx := admissionFixture(t)
	addLiveJobs(t, s, ctx, "full", maxOwnerLive)
	_, _, err := s.ops.idemReplay(ctx, idv1.OwnerClaims{Owner: "full", Space: "s"},
		tv1.CreateJobReq{Space: "s", Conversation: "c", Input: "x", Idem: "new"})
	testkit.Deny(t, "sys.task-admission-owner-ceiling", herrors.CodeOf(err) == herrors.CodeUnavailable)
	addLiveJobs(t, s, ctx, "room", maxOwnerLive-1)
	if _, _, err = s.ops.idemReplay(ctx, idv1.OwnerClaims{Owner: "room", Space: "s"},
		tv1.CreateJobReq{Space: "s", Conversation: "c", Input: "x", Idem: "new"}); err != nil {
		t.Fatalf("owner below ceiling refused: %v", err)
	}
}

func TestGlobalRunningCeilingBlocksClaim(t *testing.T) {
	t.Parallel()
	s, ctx := admissionFixture(t)
	for range maxGlobalLive {
		if err := addMachine(s, ctx, newID("runjob"), "running"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.disp.claim(ctx); err != errNoClaim {
		t.Fatalf("claim at global ceiling: %v", err)
	}
}
