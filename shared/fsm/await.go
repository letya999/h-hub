package fsm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	herrors "github.com/letya999/h-hub/shared/errors"
)

// AwaitOutbox waits for a particular external effect to be recorded as done.
func AwaitOutbox(ctx context.Context, db *sql.DB, kind, id, topic string) error {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		var pending bool
		var failure string
		err := db.QueryRowContext(ctx, `SELECT done_at IS NULL,failure_code FROM fsm.outbox
			WHERE kind=$1 AND machine_id=$2 AND topic=$3
			ORDER BY (done_at IS NULL) DESC, seq DESC LIMIT 1`, kind, id, topic).Scan(&pending, &failure)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read FSM effect outcome: %w", err)
		}
		if !pending {
			if failure != "" {
				return fmt.Errorf("FSM effect outcome: %w", herrors.New(herrors.CodeUncertain, "err.uncertain").With("effect_code", failure))
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("await FSM effect: %w", ctx.Err())
		case <-tick.C:
		}
	}
}
