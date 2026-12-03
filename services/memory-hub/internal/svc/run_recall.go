package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/store"
)

func (s *memorySnapshot) loadDocuments(files map[string]string) error {
	for _, path := range slices.Sorted(maps.Keys(files)) {
		if strings.HasPrefix(path, "inbox/") {
			continue
		}
		doc, err := parseVaultFile(files[path])
		if err != nil {
			return fmt.Errorf("decode published memory topic: %w", err)
		}
		topic := mv1.Topic{Path: path, Summary: doc.Summary}
		view := mv1.Document{Topic: topic, Lines: doc.Lines}
		s.docs[path] = view
		if strings.HasPrefix(path, "pinned/") {
			s.pinned = append(s.pinned, view)
		} else {
			s.topics = append(s.topics, topic)
		}
	}
	return nil
}

func viewMemory(s *memorySnapshot, path string) (mv1.RecallResp, error) {
	if !validVaultPath(path) {
		return mv1.RecallResp{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	res := mv1.RecallResp{Results: []mv1.Evidence{}}
	if doc, ok := s.docs[path]; ok {
		res.View = &doc
	}
	return res, checkDocumentBudget(res)
}

func checkDocumentBudget(res mv1.RecallResp) error {
	raw, err := json.Marshal(res)
	if err != nil {
		return fmt.Errorf("encode recall document: %w", err)
	}
	if len(raw) > mv1.DocumentBudget {
		return herrors.New(herrors.CodeInvalid, "err.memory-budget")
	}
	return nil
}

func projectMemory(ctx context.Context, s *Server, snap *memorySnapshot, req mv1.RecallReq) (mv1.RecallResp, error) {
	res := mv1.RecallResp{Results: []mv1.Evidence{}, Topics: snap.topics, Pinned: snap.pinned}
	if err := checkDocumentBudget(res); err != nil {
		return mv1.RecallResp{}, err
	}
	refs, err := bindRecall(ctx, s, snap, req)
	if err != nil || len(refs) == 0 {
		return res, err
	}
	res.Results, err = snap.boundedResults(snap.selectFacts(mv1.RecallReq{Refs: refs}, s.clock.Now(), nil), false)
	return res, err
}

func bindRecall(ctx context.Context, s *Server, snap *memorySnapshot, req mv1.RecallReq) ([]string, error) {
	refs, err := store.Transaction(ctx, s.db, func(tx *sql.Tx) ([]string, error) {
		if req.Query != "" {
			if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,1))`, vaultName(req.Scope)+":"+req.Run); err != nil {
				return nil, fmt.Errorf("lock run recall: %w", err)
			}
		}
		var raw []byte
		err := tx.QueryRowContext(ctx, `SELECT refs FROM memory_run_recall WHERE owner=$1 AND space=$2 AND run=$3`,
			req.Owner, req.Space, req.Run).Scan(&raw)
		switch {
		case err == nil:
			var refs []string
			if err := json.Unmarshal(raw, &refs); err != nil {
				return nil, fmt.Errorf("decode run recall references: %w", err)
			}
			return refs, nil
		case !errors.Is(err, sql.ErrNoRows):
			return nil, fmt.Errorf("read run recall: %w", err)
		case req.Query == "":
			return nil, herrors.New(herrors.CodeConflict, "err.memory-uncertain")
		}
		return saveRecall(ctx, tx, s, snap, req)
	})
	if err != nil {
		return nil, fmt.Errorf("bind run recall: %w", err)
	}
	return refs, nil
}

func saveRecall(ctx context.Context, tx *sql.Tx, s *Server, snap *memorySnapshot, req mv1.RecallReq) ([]string, error) {
	use, err := recentPathUse(ctx, tx, req.Scope)
	if err != nil {
		return nil, err
	}
	results, err := snap.boundedResults(snap.selectFacts(req, s.clock.Now(), use), true)
	if err != nil {
		return nil, err
	}
	refs := (mv1.RecallResp{Results: results}).References()
	raw, err := json.Marshal(refs)
	if err != nil {
		return nil, fmt.Errorf("encode run recall references: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO memory_run_recall(owner,space,run,refs) VALUES($1,$2,$3,$4)`,
		req.Owner, req.Space, req.Run, raw); err != nil {
		return nil, fmt.Errorf("insert run recall: %w", err)
	}
	return refs, nil
}

func recordCitations(ctx context.Context, s *Server, snap *memorySnapshot, req mv1.RecallReq) error {
	_, err := store.Transaction(ctx, s.db, func(tx *sql.Tx) (int, error) {
		for _, path := range req.Citations {
			if _, ok := snap.docs[path]; !ok {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO memory_path_use(owner,space,run,path)
				SELECT owner,space,run,$4 FROM memory_run_recall WHERE owner=$1 AND space=$2 AND run=$3 ON CONFLICT DO NOTHING`,
				req.Owner, req.Space, req.Run, path); err != nil {
				return 0, fmt.Errorf("record memory citation: %w", err)
			}
		}
		return 0, nil
	})
	if err != nil {
		return fmt.Errorf("save memory citations: %w", err)
	}
	return nil
}

func recentPathUse(ctx context.Context, tx *sql.Tx, scope mv1.Scope) (map[string]int, error) {
	rows, err := tx.QueryContext(ctx, `SELECT path, count(*) FROM memory_path_use
		WHERE owner=$1 AND space=$2 AND recorded_at>now()-interval '30 days' GROUP BY path`, scope.Owner, scope.Space)
	if err != nil {
		return nil, fmt.Errorf("read memory citation counts: %w", err)
	}
	defer rows.Close() //nolint:errcheck // row iteration reports errors
	use := map[string]int{}
	for rows.Next() {
		var path string
		var n int
		if err := rows.Scan(&path, &n); err != nil {
			return nil, fmt.Errorf("scan memory citation count: %w", err)
		}
		use[path] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate memory citation counts: %w", err)
	}
	return use, nil
}

func (s *memorySnapshot) boundedResults(indexes []int, excludePinned bool) ([]mv1.Evidence, error) {
	out := []mv1.Evidence{}
	size := len(`{"results":[]}`)
	for _, i := range indexes {
		e := s.facts[i].evidence
		if excludePinned && strings.HasPrefix(e.Path, "pinned/") {
			continue
		}
		encoded, err := json.Marshal(e)
		if err != nil {
			return nil, fmt.Errorf("encode memory evidence: %w", err)
		}
		if size+len(encoded)+1 <= mv1.RecallBudget {
			out = append(out, e)
			size += len(encoded) + 1
		}
		if len(out) == mv1.MaxResults {
			break
		}
	}
	return out, nil
}
