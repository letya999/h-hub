// Package svc owns confirmed memory and its derived search index.
package svc

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"time"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	"github.com/letya999/h-hub/shared/clock"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/log"
	"github.com/letya999/h-hub/shared/store"
)

//go:embed migrations
var migrations embed.FS

const proposalKind = "memory_proposal"
const approvalTTL = 30 * time.Minute

type Server struct {
	db    *sql.DB
	vault vaultStorage
	clock clock.Clock
	m     *fsm.Machine
}

func Open(ctx context.Context, db *sql.DB, vault *os.Root, clk clock.Clock) (*Server, error) {
	if err := store.Migrate(ctx, db, migrations, "migrations"); err != nil {
		return nil, fmt.Errorf("memory migrations: %w", err)
	}
	if err := fsm.EnsureSchema(ctx, db, "fsm"); err != nil {
		return nil, fmt.Errorf("memory fsm: %w", err)
	}
	m, err := fsm.New(fsm.Spec{Kind: proposalKind, Final: []string{"published", "expired", "stale", "uncertain"},
		Edges: []fsm.Edge{
			{From: "staged", Event: "approve", To: "publishing"},
			{From: "staged", Event: "expire", To: "expired"},
			{From: "publishing", Event: "apply", To: "published"},
			{From: "publishing", Event: "stale", To: "stale"},
		}, Deadlines: map[string]fsm.Deadline{
			"staged":     {Event: "expire", Actor: "memory-hub", TTL: approvalTTL},
			"publishing": {Event: "stale", Actor: "memory-hub", TTL: mv1.PublicationWindow},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("memory proposal machine: %w", err)
	}
	return &Server{db: db, vault: vaultStorage{root: vault, clock: clk}, clock: clk, m: m}, nil
}

func (s *Server) Mux(verify httpapi.Verifier) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/v1/Stage", memoryOp(verify, s.stageProposal))
	mux.Handle("/v1/Remember", memoryOp(verify, s.remember))
	mux.Handle("/v1/Publish", memoryOp(verify, s.publish))
	mux.Handle("/v1/Recall", memoryOp(verify, func(ctx context.Context, r mv1.RecallReq, _ string) (mv1.RecallResp, error) {
		return s.recall(ctx, r)
	}))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if s.db.PingContext(r.Context()) != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		httpapi.WriteJSON(w, map[string]string{"status": "ok"})
	})
	return mux
}

func memoryOp[R, O any](verify httpapi.Verifier, handle func(context.Context, R, string) (O, error)) http.HandlerFunc {
	return httpapi.HandleAuth(verify, func(w http.ResponseWriter, r *http.Request, p httpapi.Principal) error {
		if p.Sub != "tool-hub" || r.Method != http.MethodPost {
			return herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		var req R
		if err := httpapi.Decode(r, &req); err != nil {
			return fmt.Errorf("decode memory request: %w", err)
		}
		res, err := handle(r.Context(), req, r.Header.Get("Idempotency-Key"))
		if err != nil {
			return err
		}
		httpapi.WriteJSON(w, res)
		return nil
	})
}

func (s *Server) Loops(ctx context.Context, l *log.L) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fsm.DispatchOutbox(ctx, s.db, fsm.OutboxPass{Now: s.clock.Now, Kind: proposalKind, Limit: 16, Retry: time.Second}, fsm.ApplyEffect(s.applyEffect), l)
			if err := s.sweep(ctx); err != nil && ctx.Err() == nil {
				l.Error(ctx, "sweep memory proposals", err)
			}
		}
	}
}

func (s *Server) sweep(ctx context.Context) error {
	now := s.clock.Now()
	rows, err := s.m.DueRows(ctx, s.db, now, 16)
	if err != nil {
		return fmt.Errorf("list due memory operations: %w", err)
	}
	for _, row := range rows {
		if row.State == "publishing" {
			if _, err := s.apply(ctx, row.ID); err != nil && herrors.CodeOf(err) != herrors.CodeConflict {
				return err
			}
			continue
		}
		if _, err := s.m.SweepRow(ctx, s.db, row.ID, now, clearMemoryBody); err != nil {
			return fmt.Errorf("expire staged memory draft: %w", err)
		}
	}
	return nil
}

func clearMemoryBody(ctx context.Context, tx *sql.Tx, change fsm.Change) error {
	_, err := tx.ExecContext(ctx, `UPDATE memory_proposals SET body='' WHERE id=$1`, change.ID)
	if err != nil {
		return fmt.Errorf("clear memory intent body: %w", err)
	}
	return nil
}

func digest(s string) string {
	hash := sha256.Sum256([]byte(s))
	return hex.EncodeToString(hash[:])
}

func (v *vaultStorage) lockWriter(scope mv1.Scope) func() {
	writer := &v.writers[scopeIndex(scope)]
	writer.Lock()
	return writer.Unlock
}

func scopeIndex(scope mv1.Scope) byte { return sha256.Sum256([]byte(vaultName(scope)))[0] % 64 }
