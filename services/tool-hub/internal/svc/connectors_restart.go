package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
)

const connectorCatalogTopic = "connector-refresh-catalog"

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
