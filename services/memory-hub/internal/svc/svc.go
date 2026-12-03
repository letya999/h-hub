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
	db        *sql.DB
	vault     vaultStorage
	clock     clock.Clock
	m         *fsm.Machine
	extractor *fsm.Machine
	modelURL  string
}

func Open(ctx context.Context, db *sql.DB, vault *os.Root, clk clock.Clock, modelURL string) (*Server, error) {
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
	extractor, err := extractionMachine()
	if err != nil {
		return nil, err
	}
	return &Server{db: db, vault: vaultStorage{root: vault, clock: clk}, clock: clk, m: m, extractor: extractor, modelURL: modelURL}, nil
}

func (s *Server) Mux(verify httpapi.Verifier) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/v1/Stage", memoryOp(verify, "tool-hub", s.stageProposal))
	mux.Handle("/v1/Remember", memoryOp(verify, "tool-hub", s.remember))
	mux.Handle("/v1/Publish", memoryOp(verify, "tool-hub", s.publish))
	mux.Handle("/v1/Extract", memoryOp(verify, "task-engine", func(ctx context.Context, r mv1.ExtractReq, key string) (mv1.ExtractResp, error) {
		return extractTurn(ctx, s, r, key)
	}))
	mux.Handle("/v1/Recall", memoryOp(verify, "tool-hub", func(ctx context.Context, r mv1.RecallReq, _ string) (mv1.RecallResp, error) {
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

func memoryOp[R, O any](verify httpapi.Verifier, sender string, handle func(context.Context, R, string) (O, error)) http.HandlerFunc {
	return httpapi.HandleAuth(verify, func(w http.ResponseWriter, r *http.Request, p httpapi.Principal) error {
		if p.Sub != sender || r.Method != http.MethodPost {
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
			if _, err := s.extractor.Sweep(ctx, s.db, s.clock.Now(), 16, nil); err != nil && ctx.Err() == nil {
				l.Error(ctx, "sweep expired memory extraction", err)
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
