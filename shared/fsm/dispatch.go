package fsm

import (
	"context"
	"database/sql"
	"time"

	"github.com/letya999/h-hub/shared/log"
)

// OutboxPass selects one durable lane and its retry interval.
type OutboxPass struct {
	Now       func() time.Time
	Kind      string
	SkipTopic string
	OtherKind bool
	Limit     int
	Retry     time.Duration
}

// EffectHandler reports whether an idempotent effect completed.
type EffectHandler func(context.Context, OutEffect) (bool, error)

// DispatchOutbox applies one batch without postponing any service's own sweepers.
func DispatchOutbox(ctx context.Context, db *sql.DB, pass OutboxPass, handle EffectHandler, logger *log.L) {
	rows, err := outboxBatch(ctx, db, pass)
	if err != nil {
		logger.Error(ctx, "outbox read", err)
		return
	}
	for _, row := range rows {
		done, err := handle(ctx, row)
		if err != nil {
			logger.Error(ctx, "outbox effect "+row.Topic, err, "machine", row.MachineID)
		}
		if done && err == nil {
			err = MarkDone(ctx, db, "fsm", row.Seq)
		} else {
			err = DeferEffect(ctx, db, "fsm", row.Seq, pass.Now().Add(pass.Retry))
		}
		if err != nil {
			logger.Error(ctx, "outbox record", err)
		}
	}
}

func outboxBatch(ctx context.Context, db *sql.DB, pass OutboxPass) ([]OutEffect, error) {
	now := pass.Now()
	if pass.Kind == "" {
		return DueEffects(ctx, db, "fsm", now, pass.Limit)
	}
	return dueEffectsByKind(ctx, db, now, pass)
}

// ApplyEffect adapts a handler whose only incomplete outcome is an error.
func ApplyEffect(handle func(context.Context, OutEffect) error) EffectHandler {
	return func(ctx context.Context, effect OutEffect) (bool, error) {
		err := handle(ctx, effect)
		return err == nil, err
	}
}
