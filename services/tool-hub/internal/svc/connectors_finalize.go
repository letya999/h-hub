package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/log"
)

func connectorFinalizerLoop(s *Server, ctx context.Context, l *log.L) {
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			runConnectorFinalizerPass(s, ctx, l)
		}
	}
}

func runConnectorFinalizerPass(s *Server, ctx context.Context, l *log.L) {
	if _, err := connectorMachine().Sweep(ctx, s.db, s.deps.Now(), 16, connectorDeadlineHook); err != nil {
		l.Error(ctx, "connector sweep", err)
	}
	effects, err := fsm.DueEffectsKind(ctx, s.db, connectorKind, s.deps.Now(), 16)
	if err != nil {
		l.Error(ctx, "connector outbox read", err)
		return
	}
	for _, effect := range effects {
		applyConnectorEffect(s, ctx, l, effect)
	}
}

func connectorDeadlineHook(ctx context.Context, tx *sql.Tx, ch fsm.Change) error {
	switch ch.Event {
	case "expire":
		if _, err := tx.ExecContext(ctx, `DELETE FROM connector_slots WHERE connector=$1`, ch.ID); err != nil {
			return fmt.Errorf("release expired connector slot: %w", err)
		}
		return connectorJournalTx(ctx, tx, ch.ID, "probe_expired")
	case "recheck":
		if _, err := tx.ExecContext(ctx, `INSERT INTO fsm.outbox(kind,machine_id,topic,payload) VALUES('connector',$1,'connector-finalize',$2)`, ch.ID, []byte(ch.ID)); err != nil {
			return fmt.Errorf("connector recheck effect: %w", err)
		}
	}
	return nil
}

func applyConnectorEffect(s *Server, ctx context.Context, l *log.L, effect fsm.OutEffect) {
	if err := runConnectorEffect(ctx, s, effect); err != nil {
		l.Error(ctx, effect.Topic, err, "connector", effect.MachineID)
		if err := fsm.DeferEffect(ctx, s.db, "fsm", effect.Seq, s.deps.Now().Add(time.Second)); err != nil {
			l.Error(ctx, "connector effect defer", err)
		}
		return
	}
	if err := fsm.MarkDone(ctx, s.db, "fsm", effect.Seq); err != nil {
		l.Error(ctx, "connector effect done", err)
	}
}

func runConnectorEffect(ctx context.Context, s *Server, effect fsm.OutEffect) error {
	switch effect.Topic {
	case "connector-finalize":
		return finalizeConnector(ctx, s, effect.MachineID)
	case connectorCatalogTopic:
		return requestConnectorCatalog(ctx, s, effect.Payload)
	default:
		return fmt.Errorf("unknown connector effect %q", effect.Topic)
	}
}

func finalizeConnector(ctx context.Context, s *Server, id string) error {
	conn, err := connectorByID(ctx, s.db, id)
	if err != nil {
		return err
	}
	done, err := connectorZeroDone(ctx, s.db, id)
	if err != nil || conn.state == "gone" && done {
		return err
	}
	pending, err := pendingConnectorResources(ctx, s.db, id)
	if err != nil {
		return err
	}
	controller, err := s.spawnClient(ctx)
	if err != nil {
		return err
	}
	scope, err := controller.VerifyWorker(ctx, sv1.VerifyWorkerReq{
		Owner: conn.owner, Space: conn.space, Scope: connectorScopeOf(conn.id),
	})
	if err != nil {
		return fmt.Errorf("seal connector worker scope: %w", err)
	}
	for _, r := range pending {
		if err := finalizeConnectorResource(ctx, s, controller, conn, r); err != nil {
			return err
		}
	}
	if !scope.Absent {
		return fmt.Errorf("connector scope absence unverified: %s", scope.Detail)
	}
	return completeConnectorZero(ctx, s, conn)
}

func connectorZeroDone(ctx context.Context, db *sql.DB, id string) (bool, error) {
	var done bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM connector_zero_receipts WHERE connector=$1)`, id).Scan(&done)
	if err != nil {
		return false, fmt.Errorf("connector receipt check: %w", err)
	}
	return done, nil
}

type connectorResource struct{ kind, ref, generation, lease string }

func pendingConnectorResources(ctx context.Context, db *sql.DB, id string) ([]connectorResource, error) {
	rows, err := db.QueryContext(ctx, `SELECT kind,ref,generation,lease FROM connector_resources WHERE connector=$1 AND cleared_at IS NULL ORDER BY kind,ref`, id)
	if err != nil {
		return nil, fmt.Errorf("connector resources: %w", err)
	}
	defer rows.Close() //nolint:errcheck // best-effort close after scan
	var pending []connectorResource
	for rows.Next() {
		var r connectorResource
		if err := rows.Scan(&r.kind, &r.ref, &r.generation, &r.lease); err != nil {
			return nil, fmt.Errorf("connector resource scan: %w", err)
		}
		pending = append(pending, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("connector resource rows: %w", err)
	}
	return pending, nil
}

func finalizeConnectorResource(ctx context.Context, s *Server, controller *sv1.Client, conn connectorRow, r connectorResource) error {
	if r.kind != "worker" {
		return fmt.Errorf("unknown connector resource owner %s", r.kind)
	}
	if err := retireConnectorWorker(ctx, controller, conn, r); err != nil {
		return err
	}
	verify, err := controller.VerifyWorker(ctx, sv1.VerifyWorkerReq{Owner: conn.owner, Space: conn.space, Worker: r.ref})
	if err != nil {
		return fmt.Errorf("verify worker owner: %w", err)
	}
	if !verify.Absent {
		return fmt.Errorf("worker absence unverified: %s", verify.Detail)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE connector_resources SET cleared_at=now() WHERE connector=$1 AND kind=$2 AND ref=$3`, conn.id, r.kind, r.ref); err != nil {
		return fmt.Errorf("clear connector resource: %w", err)
	}
	return connectorJournal(ctx, s.db, conn.id, "resource_zero:"+r.kind+":"+r.ref)
}

func retireConnectorWorker(ctx context.Context, controller *sv1.Client, conn connectorRow, r connectorResource) error {
	_, err := controller.WorkerLease(ctx, sv1.WorkerLeaseReq{Owner: conn.owner, Space: conn.space,
		Worker: r.ref, Generation: r.generation, Lease: r.lease, Action: sv1.RetireWorkerLease})
	if err == nil {
		return nil
	}
	code := herrors.CodeOf(err)
	if code == herrors.CodeStale || code == herrors.CodeNotFound || code == herrors.CodeConflict {
		return nil
	}
	return fmt.Errorf("retire connector worker: %w", err)
}

func completeConnectorZero(ctx context.Context, s *Server, conn connectorRow) error {
	payload, err := json.Marshal(map[string]any{"connector": conn.id, "target": conn.target, "recipe": conn.key, "resources_zero": true, "verified_at": s.deps.Now().UTC()})
	if err != nil {
		return fmt.Errorf("zero receipt encode: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("zero receipt begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	if err := connectorMachine().Transition(ctx, tx, fsm.Request{ID: conn.id, Event: "complete", Actor: "finalizer"}, nil); err != nil {
		return fmt.Errorf("connector zero transition: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO connector_zero_receipts(connector,payload) VALUES($1,$2) ON CONFLICT(connector) DO NOTHING`, conn.id, payload); err != nil {
		return fmt.Errorf("zero receipt write: %w", err)
	}
	if err := connectorJournalTx(ctx, tx, conn.id, "zero_receipt_recorded"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("zero receipt commit: %w", err)
	}
	return nil
}
