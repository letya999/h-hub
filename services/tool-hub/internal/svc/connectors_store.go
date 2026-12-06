package svc

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

const connectorKind = "connector"

func connectorMachine() *fsm.Machine {
	m, err := fsm.New(fsm.Spec{
		Kind:      connectorKind,
		Final:     []string{"failed", "gone", "expired"},
		LongLived: []string{"live", "review-stale"},
		Edges: []fsm.Edge{
			{From: "pending", Event: "activate", To: "live"},
			{From: "pending", Event: "review-oauth", To: "pending"},
			{From: "pending", Event: "reissue", To: "pending"},
			{From: "pending", Event: "fail", To: "failed"},
			{From: "pending", Event: "expire", To: "expired"},
			{From: "pending", Event: "delete", To: "deleting"},
			{From: "live", Event: "delete", To: "deleting"},
			{From: "live", Event: "rotate", To: "live"},
			{From: "live", Event: "restart", To: "live"},
			{From: "live", Event: "inventory-changed", To: "review-stale"},
			{From: "review-stale", Event: "delete", To: "deleting"},
			{From: "deleting", Event: "recheck", To: "deleting"},
			{From: "deleting", Event: "complete", To: "gone"},
		},
		Deadlines: map[string]fsm.Deadline{
			"pending":  {Event: "expire", Actor: "connector", TTL: 20 * time.Minute},
			"deleting": {Event: "recheck", Actor: "finalizer", TTL: time.Minute},
		},
	})
	if err != nil {
		panic("connector machine: " + err.Error())
	}
	return m
}

type connectorRow struct {
	id, owner, space, target, key, request string
	credentialScope, fields                string
	inventory                              string
	tools                                  json.RawMessage
	schemas                                []byte
	draft                                  []byte
	state                                  string
	attempt                                connectorAttempt
}

func (c connectorRow) probeKey() string { return "connector-probe-" + c.id + "-" + c.attempt.key() }

func scanConnector(row store.RowScanner) (connectorRow, error) {
	var c connectorRow
	err := row.Scan(&c.id, &c.owner, &c.space, &c.target, &c.key, &c.request, &c.credentialScope, &c.fields,
		&c.inventory, &c.tools, &c.schemas, &c.draft, &c.state)
	if errors.Is(err, sql.ErrNoRows) {
		return c, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if err != nil {
		return c, fmt.Errorf("connector scan: %w", err)
	}
	return c, nil
}

const connectorSelect = `SELECT c.id,c.owner,c.space,c.target,c.recipe_key,c.request_id,c.credential_scope,c.credential_fields,
	c.inventory,c.inventory_tools,c.inventory_schemas,c.draft,m.state FROM connectors c
	JOIN fsm.machines m ON m.kind='connector' AND m.id=c.id`

func connectorSlot(ctx context.Context, db *sql.DB, owner, space, target string) (connectorRow, error) {
	return scanConnector(db.QueryRowContext(ctx, connectorSelect+`
		JOIN connector_slots sl ON sl.connector=c.id
		WHERE sl.owner=$1 AND sl.space=$2 AND sl.target=$3`, owner, space, target))
}

func connectorByID(ctx context.Context, db *sql.DB, id string) (connectorRow, error) {
	return scanConnector(db.QueryRowContext(ctx, connectorSelect+` WHERE c.id=$1`, id))
}

type connectorCreate struct {
	owner, space, target, key string
	request                   string
	credentialScope, fields   string
	draft                     []byte
	now, deadline             time.Time
}

func createConnector(ctx context.Context, db *sql.DB, m *fsm.Machine, in connectorCreate) (connectorRow, error) {
	id := "conn-" + strings.ToLower(rand.Text())
	return store.Transaction(ctx, db, func(tx *sql.Tx) (connectorRow, error) { //nolint:wrapcheck // preserve typed connector refusals
		if err := m.Create(ctx, tx, hubClock{func() time.Time { return in.now }}, fsm.CreateReq{ID: id, Initial: "pending", Actor: "connector", Deadline: in.deadline}); err != nil {
			return connectorRow{}, fmt.Errorf("connector machine: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO connectors(id,owner,space,target,recipe_key,request_id,credential_scope,credential_fields,draft) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			id, in.owner, in.space, in.target, in.key, in.request, in.credentialScope, in.fields, in.draft); err != nil {
			return connectorRow{}, fmt.Errorf("connector row: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO connector_slots(owner,space,target,connector) VALUES($1,$2,$3,$4)`,
			in.owner, in.space, in.target, id); err != nil {
			return connectorRow{}, herrors.Wrap(herrors.CodeConflict, "err.machine-state", err)
		}
		if err := connectorJournalTx(ctx, tx, id, "slot_reserved"); err != nil {
			return connectorRow{}, err
		}
		return connectorRow{id: id, owner: in.owner, space: in.space, target: in.target, key: in.key, request: in.request,
			credentialScope: in.credentialScope, fields: in.fields, draft: in.draft, state: "pending", tools: json.RawMessage(`{}`)}, nil
	})
}

func connectorJournalTx(ctx context.Context, tx *sql.Tx, id, entry string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO connector_journal(connector,entry) VALUES($1,$2)`, id, entry); err != nil {
		return fmt.Errorf("connector journal: %w", err)
	}
	return nil
}

func failConnector(ctx context.Context, tx *sql.Tx, conn connectorRow) error {
	req := fsm.Request{ID: conn.id, Event: "fail", Actor: "probe"}
	if conn.credentialScope != "" {
		req.Effects = []fsm.Effect{{Topic: connectorRetireAccess, Payload: []byte(conn.request)}}
	}
	return connectorMachine().Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, ch fsm.Change) error { //nolint:wrapcheck // preserve the FSM refusal
		var id string
		err := tx.QueryRowContext(ctx, `DELETE FROM connector_slots WHERE connector=$1
			AND EXISTS (SELECT 1 FROM connectors WHERE id=$1 AND request_id=$2) RETURNING connector`, ch.ID, conn.request).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return herrors.ErrStale
		}
		if err != nil {
			return fmt.Errorf("release failed connector slot: %w", err)
		}
		return connectorJournalTx(ctx, tx, ch.ID, "probe_failed")
	})
}

func liveConnectors(ctx context.Context, db *sql.DB, space string) ([]connectorRow, error) {
	rows, err := db.QueryContext(ctx, connectorSelect+` JOIN connector_slots sl ON sl.connector=c.id
		LEFT JOIN recipe_catalog r ON r.recipe_ref=c.recipe_key
		WHERE c.space=$1 AND m.state='live' AND (r.recipe IS NULL OR (`+currentCatalogShape+`)) ORDER BY c.target`, space)
	if err != nil {
		return nil, fmt.Errorf("live connector read: %w", err)
	}
	return store.CollectRows(rows, nil, scanConnector) //nolint:wrapcheck // CollectRows supplies database context.
}
