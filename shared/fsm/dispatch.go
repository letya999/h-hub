package fsm

import (
	"context"
	"database/sql"
	"time"

	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/log"
)

const outboxAttempts = 8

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
		result := settleEffect(pass, row, done, err)
		if err != nil {
			logger.Error(ctx, "outbox effect "+row.Topic, err, "machine", row.MachineID, "terminal", result.done, "attempt", row.Attempts+1)
		}
		if err := recordEffect(ctx, db, row, result); err != nil {
			logger.Error(ctx, "outbox record", err)
		}
	}
}

func settleEffect(pass OutboxPass, row OutEffect, done bool, err error) effectSettlement {
	now := pass.Now()
	if err == nil {
		return effectSettlement{due: now.Add(pass.Retry), done: done}
	}
	code := herrors.CodeOf(err)
	switch code {
	case herrors.CodeNotFound, herrors.CodeInvalid, herrors.CodeForbidden, herrors.CodeUnauthorized:
		return effectSettlement{due: now, done: true, failed: true, code: string(code)}
	}
	if row.Attempts >= outboxAttempts-1 {
		return effectSettlement{due: now, done: true, failed: true, code: string(herrors.CodeUncertain)}
	}
	delay := min(pass.Retry<<row.Attempts, time.Minute)
	return effectSettlement{due: now.Add(delay), failed: true}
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
