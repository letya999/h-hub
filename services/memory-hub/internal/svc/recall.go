package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/store"
)

const visibleRevisions = `WITH latest AS (
	SELECT DISTINCT ON (entry) id, entry, hash, job, run, kind, length
	FROM memory_revisions WHERE owner=$1 AND space=$2 ORDER BY entry, sequence DESC
), visible AS (SELECT * FROM latest WHERE kind<>'forget') `

const searchRevisions = visibleRevisions + `, corpus AS (
	SELECT count(*)::float8 AS n, GREATEST(COALESCE(avg(length),0),1)::float8 AS avg_length FROM visible
), matches AS (
	SELECT t.term, t.frequency::float8 AS tf, v.id, v.length,
	       count(*) OVER (PARTITION BY t.term)::float8 AS df
	FROM visible v JOIN memory_terms t ON t.revision=v.id WHERE t.term=ANY($3::text[])
), ranks AS (
	SELECT m.id, sum(ln(1+(c.n-m.df+0.5)/(m.df+0.5))*m.tf*2.2/
	       (m.tf+1.2*(0.25+0.75*m.length/c.avg_length))) AS score
	FROM matches m CROSS JOIN corpus c GROUP BY m.id
)
SELECT v.id,v.entry,v.hash,v.job,v.run,v.kind FROM visible v JOIN ranks r ON r.id=v.id
ORDER BY r.score DESC,v.id LIMIT $4`

const resolveRevisions = visibleRevisions + `SELECT id,entry,hash,job,run,kind FROM visible
WHERE id=ANY($3::text[]) ORDER BY array_position($3::text[],id) LIMIT $4`

func tokenize(text string) (map[string]int, int) {
	terms := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r) })
	freq := make(map[string]int)
	for _, term := range terms {
		freq[term]++
	}
	return freq, len(terms)
}

func indexTerms(ctx context.Context, tx *sql.Tx, id string, terms map[string]int) error {
	keys := make([]string, 0, len(terms))
	counts := make([]int32, 0, len(terms))
	for key, count := range terms {
		keys = append(keys, key)
		counts = append(counts, int32(count))
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO memory_terms(revision,term,frequency)
		SELECT $1,term,frequency FROM unnest($2::text[],$3::int[]) AS t(term,frequency)`, id, keys, counts); err != nil {
		return fmt.Errorf("index memory terms: %w", err)
	}
	return nil
}

func (s *Server) recall(ctx context.Context, req mv1.RecallReq) (mv1.RecallResp, error) {
	out := mv1.RecallResp{Results: []mv1.Evidence{}}
	if !req.Valid() {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	query, args, err := recallQuery(req)
	if err != nil || len(args) == 0 {
		return out, err
	}
	rows, err := s.db.QueryContext(ctx, query, req.Owner, req.Space, args, mv1.MaxResults)
	if err != nil {
		return out, fmt.Errorf("query memory evidence: %w", err)
	}
	defer rows.Close() //nolint:errcheck // row iteration reports errors
	return s.readEvidence(rows)
}

func recallQuery(req mv1.RecallReq) (string, []string, error) {
	if len(req.Refs) > 0 {
		for _, ref := range req.Refs {
			if !mv1.ValidRevision(ref) {
				return "", nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
			}
		}
		return resolveRevisions, req.Refs, nil
	}
	terms, _ := tokenize(req.Query)
	keys := make([]string, 0, len(terms))
	for term := range terms {
		keys = append(keys, term)
	}
	return searchRevisions, keys, nil
}

func (s *Server) readEvidence(rows *sql.Rows) (mv1.RecallResp, error) {
	out := mv1.RecallResp{Results: []mv1.Evidence{}}
	size := len(`{"results":[]}`)
	for rows.Next() {
		var e mv1.Evidence
		var hash string
		if err := rows.Scan(&e.Revision, &e.Entry, &hash, &e.Job, &e.Run, &e.Kind); err != nil {
			return out, fmt.Errorf("scan memory evidence: %w", err)
		}
		text, err := s.readRevision(e.Revision, hash)
		if err != nil {
			return out, err
		}
		e.Text = text
		encoded, err := json.Marshal(e)
		if err != nil {
			return out, fmt.Errorf("encode memory evidence: %w", err)
		}
		if size+len(encoded)+1 > mv1.RecallBudget {
			continue
		}
		size += len(encoded) + 1
		out.Results = append(out.Results, e)
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("iterate memory evidence: %w", err)
	}
	return out, nil
}

// Rebuild verifies all published records before replacing derived search terms.
func (s *Server) Rebuild(ctx context.Context) error {
	_, err := store.Transaction(ctx, s.db, func(tx *sql.Tx) (int, error) {
		if _, err := tx.ExecContext(ctx, `LOCK TABLE memory_revisions IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return 0, fmt.Errorf("lock revisions for rebuild: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM memory_terms`); err != nil {
			return 0, fmt.Errorf("reset memory index: %w", err)
		}
		return 0, s.rebuildTerms(ctx, tx)
	})
	return err //nolint:wrapcheck // preserve the file-integrity or transaction error
}

func (s *Server) rebuildTerms(ctx context.Context, tx *sql.Tx) error {
	last := ""
	for {
		page, err := revisionPage(ctx, tx, last)
		if err != nil || len(page) == 0 {
			return err
		}
		for _, r := range page {
			text, err := s.readRevision(r.id, r.hash)
			if err != nil {
				return err
			}
			terms, _ := tokenize(text)
			if err := indexTerms(ctx, tx, r.id, terms); err != nil {
				return err
			}
			last = r.id
		}
	}
}

type fileRecord struct{ id, hash string }

func revisionPage(ctx context.Context, tx *sql.Tx, last string) ([]fileRecord, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,hash FROM memory_revisions WHERE id>$1 ORDER BY id LIMIT 128`, last)
	if err != nil {
		return nil, fmt.Errorf("get published revisions: %w", err)
	}
	defer rows.Close() //nolint:errcheck // row iteration reports errors
	var page []fileRecord
	for rows.Next() {
		var r fileRecord
		if err := rows.Scan(&r.id, &r.hash); err != nil {
			return nil, fmt.Errorf("scan published revision: %w", err)
		}
		page = append(page, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate published revisions: %w", err)
	}
	return page, nil
}
