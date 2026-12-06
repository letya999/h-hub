package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/log"
	"github.com/letya999/h-hub/shared/store"
)

func connectorFinalizerLoop(s *Server, ctx context.Context, l *log.L) {
	tick := time.NewTicker(200 * time.Millisecond)
	retention := time.NewTicker(time.Hour)
	defer tick.Stop()
	defer retention.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			runConnectorFinalizerPass(s, ctx, l)
		case <-retention.C:
			if _, err := recipeMachine.Sweep(ctx, s.db, s.deps.Now(), 128, nil); err != nil {
				l.Error(ctx, "recipe review deadline", err)
			}
			if err := pruneConnectorHistory(ctx, s.db, s.deps.Now().Add(-30*24*time.Hour)); err != nil {
				l.Error(ctx, "connector history retention", err)
			}
		}
	}
}

func pruneConnectorHistory(ctx context.Context, db *sql.DB, before time.Time) error {
	_, err := db.ExecContext(ctx, `WITH settled AS MATERIALIZED (
		SELECT c.id FROM connectors c JOIN fsm.machines m ON m.kind='connector' AND m.id=c.id
		WHERE m.state IN ('failed','expired','gone') AND m.updated_at < $1
		AND NOT EXISTS (SELECT 1 FROM connector_slots s WHERE s.connector=c.id)
		AND NOT EXISTS (SELECT 1 FROM connector_resources r WHERE r.connector=c.id AND r.cleared_at IS NULL)
		AND NOT EXISTS (SELECT 1 FROM fsm.outbox o WHERE o.done_at IS NULL AND (
			(o.kind='connector' AND o.machine_id=c.id) OR ((o.kind='owner_request' OR o.topic='connector-removal-status') AND EXISTS (
				SELECT 1 FROM owner_requests r WHERE r.id=o.machine_id
				AND (r.id=c.request_id OR strpos(r.action_key,c.id)>0)))))
		ORDER BY m.updated_at,c.id LIMIT 128 FOR UPDATE OF m SKIP LOCKED
	), attempts AS (SELECT id::text AS id FROM connector_attempts WHERE connector IN (SELECT id FROM settled)),
	history AS (DELETE FROM fsm.history WHERE (kind='connector' AND id IN (SELECT id FROM settled))
		OR (kind='connector-attempt' AND id IN (SELECT id FROM attempts))),
	effects AS (DELETE FROM fsm.outbox WHERE kind='connector' AND machine_id IN (SELECT id FROM settled)),
	machines AS (DELETE FROM fsm.machines WHERE (kind='connector' AND id IN (SELECT id FROM settled))
		OR (kind='connector-attempt' AND id IN (SELECT id FROM attempts)))
	DELETE FROM connectors WHERE id IN (SELECT id FROM settled)`, before)
	if err != nil {
		return fmt.Errorf("prune settled connector history: %w", err)
	}
	return nil
}

func runConnectorFinalizerPass(s *Server, ctx context.Context, l *log.L) {
	if _, err := connectorMachine().Sweep(ctx, s.db, s.deps.Now(), 16, connectorDeadlineHook); err != nil {
		l.Error(ctx, "connector sweep", err)
	}
	if _, err := attemptMachine.Sweep(ctx, s.db, s.deps.Now(), 16, expireConnectorAttempt); err != nil {
		l.Error(ctx, "connector attempt sweep", err)
	}
	pass := fsm.OutboxPass{Now: s.deps.Now, Kind: connectorKind, Limit: 16, Retry: time.Second}
	fsm.DispatchOutbox(ctx, s.db, pass, func(ctx context.Context, effect fsm.OutEffect) (bool, error) {
		if effect.Topic == removalStatusTopic {
			return publishRemoval(ctx, s, effect)
		}
		err := runConnectorEffect(ctx, s, effect)
		return err == nil, err
	}, l)
	attemptPass := fsm.OutboxPass{Now: s.deps.Now, Kind: attemptKind, Limit: 8, Retry: time.Second}
	fsm.DispatchOutbox(ctx, s.db, attemptPass, fsm.ApplyEffect(func(ctx context.Context, effect fsm.OutEffect) error {
		return publishAttemptOperation(ctx, s, effect)
	}), l)
}

func connectorDeadlineHook(ctx context.Context, tx *sql.Tx, ch fsm.Change) error {
	switch ch.Event {
	case "expire":
		if _, err := tx.ExecContext(ctx, `DELETE FROM connector_slots WHERE connector=$1`, ch.ID); err != nil {
			return fmt.Errorf("release expired connector slot: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO fsm.outbox(kind,machine_id,topic,payload)
			SELECT 'connector',id,$2,convert_to(request_id,'UTF8') FROM connectors WHERE id=$1 AND credential_scope <> ''`,
			ch.ID, connectorRetireAccess); err != nil {
			return fmt.Errorf("queue expired credential removal: %w", err)
		}
		return connectorJournalTx(ctx, tx, ch.ID, "probe_expired")
	case "recheck":
		if _, err := tx.ExecContext(ctx, `INSERT INTO fsm.outbox(kind,machine_id,topic,payload) VALUES('connector',$1,'connector-finalize',$2)`, ch.ID, []byte(ch.ID)); err != nil {
			return fmt.Errorf("connector recheck effect: %w", err)
		}
	}
	return nil
}

func runConnectorEffect(ctx context.Context, s *Server, effect fsm.OutEffect) error {
	switch effect.Topic {
	case "connector-finalize":
		return finalizeConnector(ctx, s, effect.MachineID)
	case connectorCatalogTopic:
		return requestConnectorCatalog(ctx, s, effect.Payload)
	case connectorRetireAccess:
		conn, err := connectorByID(ctx, s.db, effect.MachineID)
		if err != nil {
			return err
		}
		conn.request = string(effect.Payload)
		return closeConnectorSecret(ctx, s, conn)
	default:
		return fmt.Errorf("unknown connector effect %q", effect.Topic)
	}
}

func finalizeConnector(ctx context.Context, s *Server, id string) error {
	conn, err := connectorByID(ctx, s.db, id)
	if err != nil {
		return err
	}
	if conn.state == "gone" {
		return nil
	}
	if err := closeConnectorSecret(ctx, s, conn); err != nil {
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
	if !scope.Absent {
		return fmt.Errorf("connector scope absence unverified: %s", scope.Detail)
	}
	return completeConnectorZero(ctx, s, conn)
}

func completeConnectorZero(ctx context.Context, s *Server, conn connectorRow) error {
	payload, err := json.Marshal(map[string]any{"connector": conn.id, "target": conn.target, "recipe": conn.key, "resources_zero": true, "verified_at": s.deps.Now().UTC()})
	if err != nil {
		return fmt.Errorf("zero receipt encode: %w", err)
	}
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // preserve typed connector refusals
		if err := connectorMachine().Transition(ctx, tx, fsm.Request{ID: conn.id, Event: "complete", Actor: "finalizer"}, nil); err != nil {
			return fmt.Errorf("connector zero transition: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM connector_slots WHERE connector=$1`, conn.id); err != nil {
			return fmt.Errorf("release verified connector slot: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO connector_zero_receipts(connector,payload) VALUES($1,$2) ON CONFLICT(connector) DO NOTHING`, conn.id, payload); err != nil {
			return fmt.Errorf("zero receipt write: %w", err)
		}
		return connectorJournalTx(ctx, tx, conn.id, "zero_receipt_recorded")
	})
}
