package fsm

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"
)

// Wake tells every waiting worker to reload its durable schedule.
type Wake struct {
	mu     sync.Mutex
	notice chan struct{}
}

func (w *Wake) Signal() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.notice != nil {
		close(w.notice)
		w.notice = nil
	}
}

func (w *Wake) watch() <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.notice == nil {
		w.notice = make(chan struct{})
	}
	return w.notice
}

// Run starts with a bounded work pass so restart reloads any pending deadlines.
func (w *Wake) Run(ctx context.Context, now func() time.Time, pass func(context.Context) (time.Time, error), report func(error)) {
	for ctx.Err() == nil {
		notice := w.watch()
		next, err := pass(ctx)
		if err != nil && ctx.Err() == nil {
			report(err)
			next = now().Add(time.Second)
		}
		waitForWork(ctx, notice, next, now())
	}
}

func waitForWork(ctx context.Context, notice <-chan struct{}, next, now time.Time) {
	var due <-chan time.Time
	if !next.IsZero() {
		timer := time.NewTimer(next.Sub(now))
		defer timer.Stop()
		due = timer.C
	}
	select {
	case <-ctx.Done():
	case <-notice:
	case <-due:
	}
}

func NextPostgresWork(ctx context.Context, db *sql.DB, kind, skipTopic string) (time.Time, error) {
	var next sql.NullTime
	if err := db.QueryRowContext(ctx, `SELECT min(wake_at) FROM (
		SELECT deadline_at AS wake_at FROM fsm.machines WHERE kind=$1 AND deadline_at IS NOT NULL
		UNION ALL SELECT due_at FROM fsm.outbox WHERE kind=$1 AND topic<>$2 AND done_at IS NULL
	) AS work`, kind, skipTopic).Scan(&next); err != nil {
		return time.Time{}, fmt.Errorf("read next %s deadline or effect: %w", kind, err)
	}
	return next.Time, nil
}
