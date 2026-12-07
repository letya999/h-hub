package fsm

import (
	"context"
	"database/sql"
	herrors "github.com/letya999/h-hub/shared/errors"
	"time"
)

func (m *Machine) deadlineValue(at *time.Time) any {
	if at == nil || at.IsZero() {
		return nil
	}
	if m.sqlite {
		return at.Unix()
	}
	return *at
}

func (m *Machine) compareAndSwap(ctx context.Context, tx *sql.Tx, c commit, d armed) (sql.Result, error) {
	if m.sqlite {

		wrappedValue, operationErr := tx.ExecContext(ctx, `UPDATE `+m.table("machines")+` SET
			state=?1, deadline_at=CASE WHEN ?10 IS NULL THEN ?2 ELSE min(?2, coalesce(deadline_at, ?10), ?10) END,
			deadline_event=?3, deadline_actor=?4, actor=?5, version=version+1, updated_at=?11
			WHERE kind=?6 AND id=?7 AND state=?8 AND version=?9`,
			c.chg.To, m.deadlineValue(d.at), d.event, d.actor, c.chg.Actor, m.kind,
			c.chg.ID, c.chg.From, c.version, m.deadlineValue(&c.limit), c.at.Unix())
		return wrappedValue, herrors.Context("compare and swap", operationErr)
	}

	wrappedValue, operationErr := tx.ExecContext(ctx, `UPDATE `+m.table("machines")+` SET
		state=$1, deadline_at=CASE WHEN $10::timestamptz IS NULL THEN $2::timestamptz
			ELSE LEAST($2, deadline_at, $10) END,
		deadline_event=$3, deadline_actor=$4,
		actor=$5, version=version+1, updated_at=now()
		WHERE kind=$6 AND id=$7 AND state=$8 AND version=$9`,
		c.chg.To, d.at, d.event, d.actor, c.chg.Actor, m.kind, c.chg.ID, c.chg.From, c.version,
		sql.NullTime{Time: c.limit, Valid: !c.limit.IsZero()})
	return wrappedValue, herrors.Context("compare and swap", operationErr)
}

type deadlineTime struct{ sql.NullTime }

func (d *deadlineTime) Scan(value any) error {
	if unix, ok := value.(int64); ok {
		value = time.Unix(unix, 0).UTC()
	}
	return herrors.Context("scan", d.NullTime.Scan(value))
}
