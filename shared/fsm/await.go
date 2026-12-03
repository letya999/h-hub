package fsm

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// AwaitOutbox waits for a particular external effect to be recorded as done.
func AwaitOutbox(ctx context.Context, db *sql.DB, kind, id, topic string) error {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		var pending bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM fsm.outbox
			WHERE kind=$1 AND machine_id=$2 AND topic=$3 AND done_at IS NULL)`, kind, id, topic).Scan(&pending); err != nil {
			return fmt.Errorf("read pending FSM effect: %w", err)
		}
		if !pending {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("await FSM effect: %w", ctx.Err())
		case <-tick.C:
		}
	}
}
