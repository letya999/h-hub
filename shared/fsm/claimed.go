package fsm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/letya999/h-hub/shared/log"
)

// ErrEffectWaiting postpones work without spending a failure attempt.
var ErrEffectWaiting = errors.New("effect awaits external input")

// ClaimLane bounds idempotent work independently from ordinary outbox delivery.
type ClaimLane struct {
	Kind, Topic, State string
	Lease              time.Duration
	MaxAttempts        int
	Now                func() time.Time
	Wake               *Wake
}

type ClaimedAction struct {
	Run    func(context.Context, string, bool) (string, error)
	Settle func(context.Context, *sql.Tx, string, string) error
}

type effectClaim struct {
	seq      int64
	id       string
	until    time.Time
	attempts int
}

// RunClaimLane may run in a fixed pool. Claim expiry makes unfinished work
// available after a process stops.
func RunClaimLane(ctx context.Context, db *sql.DB, lane ClaimLane, h ClaimedAction, l *log.L) {
	lane.Wake.Run(ctx, lane.Now, func(ctx context.Context) (time.Time, error) {
		if err := dispatchClaim(ctx, db, lane, h, l); err != nil {
			return time.Time{}, err
		}
		return nextClaim(ctx, db, lane)
	}, func(err error) { l.Error(ctx, "claimed outbox", err, "topic", lane.Topic) })
}

func nextClaim(ctx context.Context, db *sql.DB, lane ClaimLane) (time.Time, error) {
	var next sql.NullTime
	if err := db.QueryRowContext(ctx, `SELECT min(o.due_at) FROM fsm.outbox o JOIN fsm.machines m
		ON m.kind=o.kind AND m.id=o.machine_id
		WHERE o.kind=$1 AND o.topic=$2 AND m.state=$3 AND o.done_at IS NULL AND m.deadline_at>$4`,
		lane.Kind, lane.Topic, lane.State, lane.Now()).Scan(&next); err != nil {
		return time.Time{}, fmt.Errorf("read next claimed effect: %w", err)
	}
	return next.Time, nil
}

func claimEffect(ctx context.Context, db *sql.DB, lane ClaimLane, now time.Time) (effectClaim, error) {
	var c effectClaim
	err := db.QueryRowContext(ctx, `WITH pick AS (
		SELECT o.seq, m.deadline_at FROM fsm.outbox o JOIN fsm.machines m
		  ON m.kind=o.kind AND m.id=o.machine_id
		WHERE o.kind=$1 AND o.topic=$2 AND m.state=$3 AND o.done_at IS NULL
		  AND o.due_at<=$4 AND m.deadline_at>$4
		ORDER BY o.due_at,o.seq LIMIT 1 FOR UPDATE OF o SKIP LOCKED
	)
	UPDATE fsm.outbox o SET due_at=least(pick.deadline_at,$5), attempts=o.attempts+1
	FROM pick WHERE o.seq=pick.seq RETURNING o.seq,o.machine_id,o.due_at,o.attempts`,
		lane.Kind, lane.Topic, lane.State, now, now.Add(lane.Lease)).Scan(&c.seq, &c.id, &c.until, &c.attempts)
	if err != nil {
		return c, fmt.Errorf("claim effect: %w", err)
	}
	return c, nil
}

func dispatchClaim(ctx context.Context, db *sql.DB, lane ClaimLane, h ClaimedAction, l *log.L) error {
	c, err := claimEffect(ctx, db, lane, lane.Now())
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if c.attempts > lane.MaxAttempts {
		return settleClaim(ctx, db, c, "", h)
	}
	work, cancel := context.WithTimeout(ctx, c.until.Sub(lane.Now()))
	outcome, err := h.Run(work, c.id, c.attempts == lane.MaxAttempts)
	if err == nil {
		err = work.Err()
	}
	cancel()
	delay := claimRetryDelay(c.attempts, lane.MaxAttempts, outcome, err)
	if delay != 0 {
		return retryClaim(ctx, db, c, lane.Now().Add(delay), errors.Is(err, ErrEffectWaiting))
	}
	if err != nil {
		outcome = ""
		l.Error(ctx, "approved effect exhausted attempts", errors.New("effect failed"), "machine", c.id)
	}
	return settleClaim(ctx, db, c, outcome, h)
}

func claimRetryDelay(attempts, maxAttempts int, outcome string, err error) time.Duration {
	switch {
	case errors.Is(err, ErrEffectWaiting):
		return time.Second
	case attempts < maxAttempts && (err != nil || outcome == ""):
		return time.Second << (attempts - 1)
	default:
		return 0
	}
}

func retryClaim(ctx context.Context, db *sql.DB, c effectClaim, when time.Time, wait bool) error {
	if wait {
		c.attempts--
	}
	if _, err := db.ExecContext(ctx, `UPDATE fsm.outbox SET due_at=$1, attempts=$2
		WHERE seq=$3 AND due_at=$4 AND done_at IS NULL`, when, c.attempts, c.seq, c.until); err != nil {
		return fmt.Errorf("reschedule claimed effect: %w", err)
	}
	return nil
}

func settleClaim(ctx context.Context, db *sql.DB, c effectClaim, outcome string, h ClaimedAction) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin claimed outcome: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // best-effort rollback
	if err := h.Settle(ctx, tx, c.id, outcome); err != nil {
		return fmt.Errorf("settle claimed outcome: %w", err)
	}
	res, err := tx.ExecContext(ctx, `UPDATE fsm.outbox SET done_at=now()
		WHERE seq=$1 AND due_at=$2 AND done_at IS NULL`, c.seq, c.until)
	if err != nil {
		return fmt.Errorf("finish claimed effect: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("count claimed effect: %w", err)
	}
	if n != 1 {
		return ErrStale
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit claimed outcome: %w", err)
	}
	return nil
}
