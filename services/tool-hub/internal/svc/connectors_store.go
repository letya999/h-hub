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
)

const connectorKind = "connector"

type connectorClock struct{ now func() time.Time }

func (c connectorClock) Now() time.Time { return c.now() }

func connectorMachine() *fsm.Machine {
	m, err := fsm.New(fsm.Spec{
		Kind:      connectorKind,
		Final:     []string{"failed", "gone", "expired"},
		LongLived: []string{"live"},
		Edges: []fsm.Edge{
			{From: "pending", Event: "activate", To: "live"},
			{From: "pending", Event: "fail", To: "failed"},
			{From: "pending", Event: "expire", To: "expired"},
			{From: "live", Event: "delete", To: "deleting"},
			{From: "deleting", Event: "recheck", To: "deleting"},
			{From: "deleting", Event: "complete", To: "gone"},
		},
		Deadlines: map[string]fsm.Deadline{
			"pending":  {Event: "expire", Actor: "connector", TTL: 5 * time.Minute},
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
	inventory                              string
	tools                                  json.RawMessage
	state                                  string
}

func scanConnector(row interface{ Scan(...any) error }) (connectorRow, error) {
	var c connectorRow
	err := row.Scan(&c.id, &c.owner, &c.space, &c.target, &c.key, &c.request,
		&c.inventory, &c.tools, &c.state)
	if err != nil {
		return c, fmt.Errorf("connector scan: %w", err)
	}
	return c, nil
}

const connectorSelect = `SELECT c.id,c.owner,c.space,c.target,c.recipe_key,c.request_id,
	c.inventory,c.inventory_tools,m.state FROM connectors c
	JOIN fsm.machines m ON m.kind='connector' AND m.id=c.id`

func connectorByTarget(ctx context.Context, db *sql.DB, owner, space, target string) (connectorRow, error) {
	c, err := scanConnector(db.QueryRowContext(ctx, connectorSelect+`
		WHERE c.owner=$1 AND c.space=$2 AND c.target=$3
		ORDER BY c.created_at DESC LIMIT 1`, owner, space, target))
	if errors.Is(err, sql.ErrNoRows) {
		return c, herrors.New(herrors.CodeNotFound, "err.not-found").With("kind", "connector") //nolint:wrapcheck // shared error form
	}
	return c, err
}

func connectorSlot(ctx context.Context, db *sql.DB, owner, space, target string) (connectorRow, error) {
	c, err := scanConnector(db.QueryRowContext(ctx, connectorSelect+`
		JOIN connector_slots sl ON sl.connector=c.id
		WHERE sl.owner=$1 AND sl.space=$2 AND sl.target=$3`, owner, space, target))
	if errors.Is(err, sql.ErrNoRows) {
		return c, herrors.New(herrors.CodeNotFound, "err.not-found").With("kind", "connector_slot") //nolint:wrapcheck // shared error form
	}
	return c, err
}

func connectorByID(ctx context.Context, db *sql.DB, id string) (connectorRow, error) {
	c, err := scanConnector(db.QueryRowContext(ctx, connectorSelect+` WHERE c.id=$1`, id))
	if err != nil {
		return c, fmt.Errorf("connector read: %w", err)
	}
	return c, nil
}

type connectorCreate struct {
	owner, space, target, key string
	now                       time.Time
}

func createConnector(ctx context.Context, db *sql.DB, m *fsm.Machine, in connectorCreate) (connectorRow, error) {
	id := "conn-" + strings.ToLower(rand.Text())
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return connectorRow{}, fmt.Errorf("connector begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	if err := m.Create(ctx, tx, connectorClock{func() time.Time { return in.now }}, fsm.CreateReq{ID: id, Initial: "pending", Actor: "connector"}); err != nil {
		return connectorRow{}, fmt.Errorf("connector machine: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO connectors(id,owner,space,target,recipe_key) VALUES($1,$2,$3,$4,$5)`,
		id, in.owner, in.space, in.target, in.key); err != nil {
		return connectorRow{}, fmt.Errorf("connector row: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO connector_slots(owner,space,target,connector) VALUES($1,$2,$3,$4)`,
		in.owner, in.space, in.target, id); err != nil {
		return connectorRow{}, herrors.Wrap(herrors.CodeConflict, "err.machine-state", err)
	}
	if err := connectorJournalTx(ctx, tx, id, "slot_reserved"); err != nil {
		return connectorRow{}, err
	}
	if err := tx.Commit(); err != nil {
		return connectorRow{}, fmt.Errorf("connector create commit: %w", err)
	}
	return connectorRow{id: id, owner: in.owner, space: in.space, target: in.target, key: in.key, state: "pending", tools: json.RawMessage(`{}`)}, nil
}

func connectorJournalTx(ctx context.Context, tx *sql.Tx, id, entry string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO connector_journal(connector,entry) VALUES($1,$2)`, id, entry); err != nil {
		return fmt.Errorf("connector journal: %w", err)
	}
	return nil
}

func connectorJournal(ctx context.Context, db *sql.DB, id, entry string) error {
	if _, err := db.ExecContext(ctx, `INSERT INTO connector_journal(connector,entry) VALUES($1,$2)`, id, entry); err != nil {
		return fmt.Errorf("connector journal: %w", err)
	}
	return nil
}

func failConnector(ctx context.Context, db *sql.DB, m *fsm.Machine, id, why string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("connector fail begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	if err := m.Transition(ctx, tx, fsm.Request{ID: id, Event: "fail", Actor: "probe"}, nil); err != nil {
		return fmt.Errorf("connector fail transition: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM connector_slots WHERE connector=$1`, id); err != nil {
		return fmt.Errorf("release failed connector slot: %w", err)
	}
	if err := connectorJournalTx(ctx, tx, id, why); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("connector fail commit: %w", err)
	}
	return nil
}

func activateConnector(ctx context.Context, db *sql.DB, m *fsm.Machine, id string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("connector activate begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	if err := m.Transition(ctx, tx, fsm.Request{ID: id, Event: "activate", Actor: "owner"}, nil); err != nil {
		return fmt.Errorf("connector activate: %w", err)
	}
	if err := connectorJournalTx(ctx, tx, id, "activated"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("connector activate commit: %w", err)
	}
	return nil
}

func liveConnectors(ctx context.Context, db *sql.DB, space string) ([]connectorRow, error) {
	rows, err := db.QueryContext(ctx, connectorSelect+`
		JOIN connector_slots sl ON sl.connector=c.id
		WHERE c.space=$1 AND m.state='live' ORDER BY c.target`, space)
	if err != nil {
		return nil, fmt.Errorf("live connector read: %w", err)
	}
	defer rows.Close() //nolint:errcheck // best-effort close
	var out []connectorRow
	for rows.Next() {
		c, err := scanConnector(rows)
		if err != nil {
			return nil, fmt.Errorf("live connector scan: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("live connector rows: %w", err)
	}
	return out, nil
}
