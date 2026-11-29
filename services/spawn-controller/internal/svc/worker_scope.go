package svc

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
)

const workerScopeKind = "worker-scope"

var closedWorkerScope = newWorkerScopeMachine()

func newWorkerScopeMachine() *fsm.Machine {
	m, err := fsm.New(fsm.Spec{Kind: workerScopeKind, Final: []string{"sealed"}})
	if err != nil {
		panic("worker scope: " + err.Error())
	}
	return m
}

func workerScopeKey(space, scope string) string {
	return fmt.Sprintf("scope-%x", sha256.Sum256([]byte(space+"\x00"+scope)))
}

func sealedWorkerScope(ctx context.Context, tx *sql.Tx, key string) (bool, error) {
	var sealed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM fsm.machines
		WHERE kind=$1 AND id=$2)`, workerScopeKind, key).Scan(&sealed); err != nil {
		return false, fmt.Errorf("read worker scope seal: %w", err)
	}
	return sealed, nil
}

func requireOpenWorkerScope(ctx context.Context, tx *sql.Tx, space, scope string) error {
	sealed, err := sealedWorkerScope(ctx, tx, workerScopeKey(space, scope))
	if err != nil {
		return err
	}
	if sealed {
		return herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return nil
}

func verifyConnectorScope(s *Server, ctx context.Context, r sv1.VerifyWorkerReq) (sv1.VerifyWorkerResp, error) {
	if !connectorScope.MatchString(r.Scope) {
		return sv1.VerifyWorkerResp{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	keys, active, err := sealAndReadWorkerScope(s, ctx, r)
	if err != nil {
		return sv1.VerifyWorkerResp{}, err
	}
	if active {
		return sv1.VerifyWorkerResp{Detail: "worker machine active"}, nil
	}
	workers, err := s.deps.Docker.Workers(ctx)
	if err != nil {
		return sv1.VerifyWorkerResp{}, fmt.Errorf("inspect worker scope: %w", err)
	}
	for _, item := range workers {
		if keys[item.Key] {
			return sv1.VerifyWorkerResp{Detail: "container " + item.Generation}, nil
		}
	}
	return sv1.VerifyWorkerResp{Absent: true}, nil
}

func sealAndReadWorkerScope(s *Server, ctx context.Context, r sv1.VerifyWorkerReq) (map[string]bool, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, fmt.Errorf("begin scope seal: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	// Claims take this same lock before reserving workers.
	if _, err := ownedSpaceForUpdate(ctx, tx, r.Owner, r.Space); err != nil {
		return nil, false, err
	}
	key := workerScopeKey(r.Space, r.Scope)
	sealed, err := sealedWorkerScope(ctx, tx, key)
	if err != nil {
		return nil, false, err
	}
	if !sealed {
		err := closedWorkerScope.Create(ctx, tx, clock{s.deps.Now},
			fsm.CreateReq{ID: key, Initial: "sealed", Actor: "tool-hub"})
		if err != nil {
			return nil, false, fmt.Errorf("seal worker scope: %w", err)
		}
	}
	keys, active, err := readWorkerScope(ctx, tx, r)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, fmt.Errorf("commit worker scope seal: %w", err)
	}
	return keys, active, nil
}

func readWorkerScope(ctx context.Context, tx *sql.Tx, r sv1.VerifyWorkerReq) (map[string]bool, bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT i.id, m.state FROM intents i
		LEFT JOIN fsm.machines m ON m.kind=i.kind AND m.id=i.id
		WHERE i.kind='worker' AND i.owner=$1 AND i.space=$2 AND i.worker_scope=$3`, r.Owner, r.Space, r.Scope)
	if err != nil {
		return nil, false, fmt.Errorf("read scope workers: %w", err)
	}
	defer rows.Close() //nolint:errcheck // Rows.Err checks iteration
	keys := make(map[string]bool)
	active := false
	for rows.Next() {
		var id string
		var state sql.NullString
		if err := rows.Scan(&id, &state); err != nil {
			return nil, false, fmt.Errorf("scan scope worker: %w", err)
		}
		keys[id] = true
		active = active || state.String != "absent"
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("iterate scope workers: %w", err)
	}
	return keys, active, nil
}
