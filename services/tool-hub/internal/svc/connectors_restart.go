package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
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

func retireConnectorInventory(ctx context.Context, s *Server, conn connectorRow, passport string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	payload, err := json.Marshal(sv1.RestartReq{Space: conn.space, Digest: passport, Key: "connector-review-" + conn.id, CatalogChanged: true})
	if err != nil {
		return fmt.Errorf("encode inventory removal: %w", err)
	}
	req := fsm.Request{ID: conn.id, Event: "inventory-changed", Actor: "tool-hub", At: s.deps.Now(),
		Effects: []fsm.Effect{{Topic: connectorCatalogTopic, Payload: payload}}}
	err = store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error {
		return connectorMachine().Transition(ctx, tx, req, nil)
	})
	if err != nil && herrors.CodeOf(err) != herrors.CodeStale && herrors.CodeOf(err) != herrors.CodeConflict {
		return fmt.Errorf("retire connector inventory: %w", err)
	}
	return nil
}

func requestConnectorCatalog(ctx context.Context, s *Server, effect fsm.OutEffect) error {
	var req sv1.RestartReq
	if err := json.Unmarshal(effect.Payload, &req); err != nil {
		return fmt.Errorf("decode connector projection reload: %w", err)
	}
	controller, err := s.spawnClient(ctx)
	if err != nil {
		return err
	}
	_, err = controller.RestartRequest(ctx, req)
	if herrors.CodeOf(err) == herrors.CodeNotFound {
		conn, lookupErr := connectorByID(ctx, s.db, effect.MachineID)
		if lookupErr != nil {
			return lookupErr
		}
		if conn.state == "gone" {
			return nil
		}
	}
	return err //nolint:wrapcheck // keep the projection refusal's code
}

func retryConnectorCatalog(ctx context.Context, tx *sql.Tx, id, attempt string, now time.Time) error {
	var space string
	err := tx.QueryRowContext(ctx, `SELECT c.space FROM connectors c JOIN fsm.machines m
		ON m.kind='connector' AND m.id=c.id WHERE c.id=$1 AND m.state='live'`, id).Scan(&space)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read retry catalog scope: %w", err)
	}
	payload, err := json.Marshal(sv1.RestartReq{Space: space, Key: "connector-catalog-" + attempt, CatalogChanged: true})
	if err != nil {
		return fmt.Errorf("encode retry catalog reload: %w", err)
	}
	req := fsm.Request{ID: id, Event: "restart", Actor: "owner", At: now,
		Effects: []fsm.Effect{{Topic: connectorCatalogTopic, Payload: payload}}}
	return connectorMachine().Transition(ctx, tx, req, nil) //nolint:wrapcheck // preserve the FSM refusal
}

// A successful onboarding fences the next run until Hermes can load the new catalog.
func awaitConnectorCatalog(ctx context.Context, db *sql.DB, id string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return fsm.AwaitOutbox(ctx, db, connectorKind, id, connectorCatalogTopic) //nolint:wrapcheck // the outbox supplies the failed effect
}
