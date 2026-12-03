package svc

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/kljensen/snowball/english"
	"github.com/kljensen/snowball/russian"
	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/store"
)

const visibleFacts = `WITH latest AS (
	SELECT DISTINCT ON (entry) id,entry,hash,job,run,kind,file_path,recorded_at,source_conversation
	FROM memory_facts WHERE owner=$1 AND space=$2 ORDER BY entry,sequence DESC
) SELECT id,entry,hash,job,run,kind,file_path,recorded_at,source_conversation
FROM latest WHERE kind<>'forget' AND file_path NOT LIKE 'inbox/%' ORDER BY id`

type memorySnapshot struct {
	scope  mv1.Scope
	head   string
	facts  []indexedFact
	byID   map[string]int
	df     map[string]int
	avgLen float64
	docs   map[string]mv1.Document
	topics []mv1.Topic
	pinned []mv1.Document
}

type indexedFact struct {
	evidence mv1.Evidence
	terms    map[string]int
	length   int
	recorded time.Time
}

type snapshotSlots [8]atomic.Pointer[memorySnapshot]

func (s *Server) recall(ctx context.Context, req mv1.RecallReq) (mv1.RecallResp, error) {
	out := mv1.RecallResp{Results: []mv1.Evidence{}}
	if !req.Valid() || slices.ContainsFunc(req.Refs, invalidMemoryRef) {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	snap, err := snapshotFor(ctx, s, req.Scope)
	if err != nil {
		return out, err
	}
	if req.Path != "" {
		return viewMemory(snap, req.Path)
	}
	if len(req.Citations) > 0 {
		return out, recordCitations(ctx, s, snap, req)
	}
	if req.Run != "" {
		return projectMemory(ctx, s, snap, req)
	}
	out.Results, err = snap.boundedResults(snap.selectFacts(req, s.clock.Now(), nil), false)
	return out, err
}

func invalidMemoryRef(ref string) bool { return !mv1.ValidRevision(ref) }

func snapshotFor(ctx context.Context, s *Server, scope mv1.Scope) (*memorySnapshot, error) {
	out, err := store.Transaction(ctx, s.db, func(tx *sql.Tx) (*memorySnapshot, error) {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended($1,0))`, vaultName(scope)); err != nil {
			return nil, fmt.Errorf("lock memory snapshot: %w", err)
		}
		var head string
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT head_commit FROM memory_scopes WHERE owner=$1 AND space=$2),'')`,
			scope.Owner, scope.Space).Scan(&head); err != nil {
			return nil, fmt.Errorf("read published memory head: %w", err)
		}
		slot := s.vault.snapshots.slot(scope)
		if existing := slot.Load(); existing != nil && existing.scope == scope && existing.head == head {
			return existing, nil
		}
		snap, err := loadSnapshot(ctx, tx, &s.vault, scope, head)
		if err != nil {
			return nil, err
		}
		slot.Store(snap)
		return snap, nil
	})
	if err != nil {
		return nil, fmt.Errorf("load committed memory snapshot: %w", err)
	}
	return out, nil
}

func (slots *snapshotSlots) slot(scope mv1.Scope) *atomic.Pointer[memorySnapshot] {
	return &slots[scopeIndex(scope)%byte(len(slots))]
}

func (slots *snapshotSlots) retire(scope mv1.Scope) {
	slot := slots.slot(scope)
	if current := slot.Load(); current != nil && current.scope == scope {
		slot.CompareAndSwap(current, nil)
	}
}

func loadSnapshot(ctx context.Context, tx *sql.Tx, v *vaultStorage, scope mv1.Scope, head string) (*memorySnapshot, error) {
	snap := &memorySnapshot{scope: scope, head: head, byID: map[string]int{}, df: map[string]int{}, docs: map[string]mv1.Document{}}
	if head == "" {
		return snap, nil
	}
	files, err := v.filesAt(scope, vaultHead{Commit: head})
	if err != nil {
		return nil, err
	}
	if err := snap.loadDocuments(files); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, visibleFacts, scope.Owner, scope.Space)
	if err != nil {
		return nil, fmt.Errorf("read fact provenance: %w", err)
	}
	defer rows.Close() //nolint:errcheck // row iteration reports errors
	for rows.Next() {
		fact, err := scanIndexedFact(rows, files)
		if err != nil {
			return nil, err
		}
		snap.byID[fact.evidence.Revision] = len(snap.facts)
		snap.facts = append(snap.facts, fact)
		for term := range fact.terms {
			snap.df[term]++
		}
		snap.avgLen += float64(fact.length)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read fact provenance: %w", err)
	}
	snap.avgLen = max(1, snap.avgLen/float64(max(1, len(snap.facts))))
	return snap, nil
}

func scanIndexedFact(rows *sql.Rows, files map[string]string) (indexedFact, error) {
	var f indexedFact
	var hash string
	e := &f.evidence
	if err := rows.Scan(&e.Revision, &e.Entry, &hash, &e.Job, &e.Run, &e.Kind, &e.Path, &f.recorded, &e.Origin); err != nil {
		return f, fmt.Errorf("scan fact provenance: %w", err)
	}
	r := revisionFile{entry: e.Entry, path: e.Path, hash: hash}
	text, err := revisionText(files[revisionPath(r)], r)
	if err != nil {
		return f, err
	}
	e.Text = text
	e.Path = revisionPath(r)
	f.terms, f.length = tokenize(text)
	return f, nil
}

func (s *memorySnapshot) selectFacts(req mv1.RecallReq, now time.Time, use map[string]int) []int {
	if len(req.Refs) > 0 {
		var out []int
		for _, ref := range req.Refs {
			if i, ok := s.byID[ref]; ok {
				out = append(out, i)
			}
		}
		return out
	}
	tokens, _ := tokenize(req.Query)
	return s.rank(slices.Sorted(maps.Keys(tokens)), now, use)
}

func (s *memorySnapshot) rank(tokens []string, now time.Time, use map[string]int) []int {
	type match struct {
		i     int
		score float64
	}
	var matches []match
	for i, fact := range s.facts {
		if score := s.bm25(fact, tokens, now); score >= 0.08 {
			matches = append(matches, match{i, score * (1 + 0.01*float64(min(5, use[fact.evidence.Path])))})
		}
	}
	slices.SortStableFunc(matches, func(a, b match) int { return cmp.Compare(b.score, a.score) })
	out := make([]int, 0, len(matches))
	for _, m := range matches {
		out = append(out, m.i)
	}
	return out
}

func (s *memorySnapshot) bm25(fact indexedFact, tokens []string, now time.Time) float64 {
	n, score := float64(len(s.facts)), 0.0
	for _, term := range tokens {
		tf := float64(fact.terms[term])
		if tf == 0 {
			continue
		}
		df := float64(s.df[term])
		norm := 1.2 * (0.25 + 0.75*float64(fact.length)/s.avgLen)
		score += math.Log1p((n-df+0.5)/(df+0.5)) * tf * 2.2 / (tf + norm)
	}
	age := max(0, now.Sub(fact.recorded).Hours()/24)
	return score * (1 + 0.05*max(0, 1-age/30))
}

func tokenize(text string) (map[string]int, int) {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	freq := make(map[string]int)
	total := 0
	for _, word := range words {
		if stem := memoryStem(word); stem != "" {
			freq[stem]++
			total++
		}
	}
	return freq, total
}

func memoryStem(word string) string {
	if strings.ContainsFunc(word, func(r rune) bool { return unicode.Is(unicode.Cyrillic, r) }) {
		if russian.IsStopWord(word) {
			return ""
		}
		return russian.Stem(word, false)
	}
	if english.IsStopWord(word) {
		return ""
	}
	return english.Stem(word, false)
}

// Rebuild verifies and migrates committed data before accepting recall requests.
func (s *Server) Rebuild(ctx context.Context) error {
	if err := recoverPublications(ctx, s); err != nil {
		return err
	}
	_, err := store.Transaction(ctx, s.db, func(tx *sql.Tx) (int, error) {
		if _, err := tx.ExecContext(ctx, `LOCK TABLE memory_facts IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return 0, fmt.Errorf("lock revisions for rebuild: %w", err)
		}
		return 0, s.vault.rebuildDocuments(ctx, tx)
	})
	if err != nil {
		return fmt.Errorf("rebuild memory search: %w", err)
	}
	if err := s.vault.removeImportedFiles(); err != nil {
		return err
	}
	return replayErasures(ctx, s)
}

func (v *vaultStorage) rebuildDocuments(ctx context.Context, tx *sql.Tx) error {
	last := ""
	for {
		page, err := revisionPage(ctx, tx, last)
		if err != nil || len(page) == 0 {
			return err
		}
		for _, r := range page {
			if err := v.rebuildRevision(ctx, tx, r); err != nil {
				return err
			}
			last = r.id
		}
	}
}

func revisionPage(ctx context.Context, tx *sql.Tx, last string) ([]revisionFile, error) {
	rows, err := tx.QueryContext(ctx, `WITH current AS (
		SELECT DISTINCT ON (owner,space,entry) id,owner,space,entry,hash,vault_commit,kind,file_path
		FROM memory_facts ORDER BY owner,space,entry,sequence DESC
	) SELECT id,owner,space,entry,hash,vault_commit,file_path FROM current WHERE id>$1 AND kind<>'forget' ORDER BY id LIMIT 128`, last)
	if err != nil {
		return nil, fmt.Errorf("get published revisions: %w", err)
	}
	defer rows.Close() //nolint:errcheck // row iteration reports errors
	var page []revisionFile
	for rows.Next() {
		var r revisionFile
		if err := rows.Scan(&r.id, &r.Owner, &r.Space, &r.entry, &r.hash, &r.commit, &r.path); err != nil {
			return nil, fmt.Errorf("scan published revision: %w", err)
		}
		page = append(page, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate published revisions: %w", err)
	}
	return page, nil
}

func (v *vaultStorage) rebuildRevision(ctx context.Context, tx *sql.Tx, r revisionFile) error {
	if r.commit != "" {
		_, err := v.readVaultRevision(r)
		return err
	}
	text, err := v.readImport(r.id, r.hash)
	if err != nil {
		return err
	}
	p := proposal{ID: r.id, StageReq: mv1.StageReq{Scope: r.Scope, Change: mv1.Change{Entry: r.entry, Text: text}}}
	head, err := v.writeVaultRevision(p, v.clock.Now(), "")
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE memory_facts SET vault_commit=$1 WHERE id=$2`, head.Commit, r.id); err != nil {
		return fmt.Errorf("record migrated vault commit: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO memory_scopes(owner,space,revision,head_commit)
		VALUES($1,$2,$3,$4) ON CONFLICT(owner,space) DO UPDATE SET head_commit=EXCLUDED.head_commit`, r.Owner, r.Space, r.id, head.Commit); err != nil {
		return fmt.Errorf("publish migrated scope head: %w", err)
	}
	return nil
}

func (v *vaultStorage) removeImportedFiles() error {
	files, err := fs.ReadDir(v.root.FS(), ".")
	if err != nil {
		return fmt.Errorf("list imported memory files: %w", err)
	}
	for _, file := range files {
		id, ok := strings.CutSuffix(file.Name(), ".md")
		if !ok || !mv1.ValidRevision(id) || !file.Type().IsRegular() {
			continue
		}
		if err := v.root.Remove(file.Name()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("retire imported memory file: %w", err)
		}
	}
	if err := store.SyncDirectory(v.root, "."); err != nil {
		return fmt.Errorf("sync imported memory cleanup: %w", err)
	}
	return nil
}
