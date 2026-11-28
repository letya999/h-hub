//go:build hhubdb

package fsm

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/letya999/h-hub/shared/testkit"
)

func TestExplicitDeadlineCommitsWithMachine(t *testing.T) {
	t.Parallel()
	conn, schema := db(t)
	m := machine(t, schema)
	at := time.Now().UTC().Truncate(time.Second).Add(5 * time.Minute)
	for _, id := range []string{"rollback", "commit"} {
		tx := beginDeadlineTx(t, conn)
		if err := m.Create(t.Context(), tx, sysClock{}, CreateReq{
			ID: id, Initial: "queued", Actor: "test", Deadline: at}); err != nil {
			t.Fatal(err)
		}
		if id == "rollback" {
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			if _, err := m.State(t.Context(), conn, id); err == nil {
				t.Fatal("rolled-back machine exists")
			}
			continue
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		assertDeadline(t, conn, m, id, at)
	}
}

func TestDeadlineLimitUsesWinningStateAndTransaction(t *testing.T) {
	t.Parallel()
	for _, first := range []string{"shorten", "finish"} {
		t.Run(first, func(t *testing.T) {
			t.Parallel()
			conn, schema := db(t)
			spec := testSpec()
			spec.Schema = schema
			spec.Edges = append(spec.Edges, Edge{From: "queued", Event: "shorten", To: "queued"},
				Edge{From: "queued", Event: "finish", To: "done"})
			m, err := New(spec)
			if err != nil {
				t.Fatal(err)
			}
			const id = "job"
			create(t, conn, m, id)
			now := time.Now().UTC().Truncate(time.Second)
			earliest := now.Add(10 * time.Second)
			winner := Request{ID: id, Event: first, Actor: "test", At: now}
			if first == "shorten" {
				winner.DeadlineLimit = earliest
			}
			later := Request{ID: id, Event: "shorten", Actor: "test", At: now, DeadlineLimit: earliest.Add(time.Second)}
			raceDeadlineTransitions(t, conn, m, winner, later)
			err = transition(conn, m, later)
			if first == "finish" {
				if !errors.Is(err, ErrBadTransition) {
					t.Fatalf("late update after finish: %v", err)
				}
				assertDeadline(t, conn, m, id, time.Time{})
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			assertDeadline(t, conn, m, id, earliest)
			tx := beginDeadlineTx(t, conn)
			later.DeadlineLimit = earliest.Add(-time.Second)
			if err := m.Transition(t.Context(), tx, later, nil); err != nil {
				t.Fatal(err)
			}
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			assertDeadline(t, conn, m, id, earliest)
		})
	}
}

func raceDeadlineTransitions(t *testing.T, conn *sql.DB, m *Machine, winner, later Request) {
	t.Helper()
	ctx := t.Context()
	first, second := beginDeadlineTx(t, conn), beginDeadlineTx(t, conn)
	var pid int
	if err := second.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if err := m.Transition(ctx, first, winner, nil); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { result <- m.Transition(ctx, second, later, nil) }()
	testkit.Poll(t, 5*time.Second, 10*time.Millisecond, func() bool {
		var blocked bool
		if err := conn.QueryRowContext(ctx, "SELECT cardinality(pg_blocking_pids($1)) > 0", pid).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		return blocked
	})
	if err := first.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, ErrStale) {
		t.Fatalf("concurrent update: got %v, want stale", err)
	}
	if err := second.Rollback(); err != nil {
		t.Fatal(err)
	}
}

func beginDeadlineTx(t *testing.T, conn *sql.DB) *sql.Tx {
	t.Helper()
	tx, err := conn.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback() }) //nolint:errcheck // releases an unfinished test transaction
	return tx
}

func assertDeadline(t *testing.T, conn *sql.DB, m *Machine, id string, want time.Time) {
	t.Helper()
	var got sql.NullTime
	if err := conn.QueryRowContext(t.Context(), "SELECT deadline_at FROM "+m.table("machines")+
		" WHERE kind=$1 AND id=$2", m.Kind(), id).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got.Valid == want.IsZero() || !got.Time.Equal(want) {
		t.Fatalf("deadline: got %v, want %v", got, want)
	}
}
