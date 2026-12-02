package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

const connectorCatalogTopic = "connector-refresh-catalog"

func restartConnector(ctx context.Context, s *Server, conn connectorRow, review thv1.ConnectorReview, request string) error {
	probe, err := probeConnector(ctx, s, conn, review.Recipe, review.Passport)
	if err != nil {
		return err
	}
	probe.Restart.Key = request
	payload, err := json.Marshal(probe.Restart)
	if err != nil {
		return fmt.Errorf("encode connector restart: %w", err)
	}
	schemas, err := json.Marshal(probe.Schemas)
	if err != nil {
		return fmt.Errorf("encode restarted connector schema: %w", err)
	}
	req := fsm.Request{ID: conn.id, Event: "restart", Actor: "owner", At: s.deps.Now(),
		Effects: []fsm.Effect{{Topic: connectorCatalogTopic, Payload: payload}}}
	if err := store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := connectorMachine().Transition(ctx, tx, req, nil); err != nil {
			return fmt.Errorf("record connector restart: %w", err)
		}
		_, err := tx.ExecContext(ctx, `UPDATE connectors SET inventory_schemas=$2 WHERE id=$1`, conn.id, schemas)
		return err //nolint:wrapcheck // outer transaction labels the restart failure
	}); err != nil {
		return fmt.Errorf("queue connector restart: %w", err)
	}
	return awaitConnectorCatalog(ctx, s.db, conn.id)
}

func requestConnectorCatalog(ctx context.Context, s *Server, payload []byte) error {
	var req sv1.RestartReq
	if err := json.Unmarshal(payload, &req); err != nil {
		return fmt.Errorf("decode connector projection reload: %w", err)
	}
	controller, err := s.spawnClient(ctx)
	if err != nil {
		return err
	}
	if _, err := controller.RestartRequest(ctx, req); err != nil {
		return fmt.Errorf("request connector projection reload: %w", err)
	}
	return nil
}

// A successful onboarding fences the next run until Hermes can load the new catalog.
func awaitConnectorCatalog(ctx context.Context, db *sql.DB, id string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		var pending bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM fsm.outbox
			WHERE kind='connector' AND machine_id=$1 AND topic=$2 AND done_at IS NULL)`, id, connectorCatalogTopic).Scan(&pending); err != nil {
			return fmt.Errorf("read connector projection reload: %w", err)
		}
		if !pending {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("await connector projection reload: %w", ctx.Err())
		case <-tick.C:
		}
	}
}
