package svc

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

type inboxFact struct {
	revisionFile
	topic, summary, quoteHash string
	expires                   sql.NullTime
}

func tidyMemory(ctx context.Context, s *Server, scope mv1.Scope, limits mv1.Limits) (mv1.TidyReport, []string, error) {
	var report mv1.TidyReport
	inbox, err := currentInbox(ctx, s.db, scope)
	if err != nil {
		return report, nil, err
	}
	var candidates []string
	for _, fact := range inbox {
		preview, applied, err := tidyCandidate(ctx, s, fact, limits)
		if err != nil {
			return report, nil, err
		}
		switch applied {
		case mv1.Forget:
			report.Expired++
		case mv1.Move:
			report.Promoted++
		default:
			candidates = append(candidates, preview)
		}
	}
	report.Candidates = len(candidates)
	snap, err := snapshotFor(ctx, s, scope)
	if err != nil {
		return report, nil, err
	}
	report.Duplicates, report.Conflicts = lintFacts(snap)
	if snap.head != "" {
		if err := checkTidyBudget(s, scope, limits); err != nil {
			return report, nil, err
		}
		_, err = applyMaintenance(ctx, s, mv1.StageReq{Scope: scope, Limits: limits, Change: mv1.Change{Kind: mv1.Compact}}, "")
	}
	return report, candidates, err
}

func currentInbox(ctx context.Context, db *sql.DB, scope mv1.Scope) ([]inboxFact, error) {
	rows, err := db.QueryContext(ctx, `WITH current AS (
		SELECT DISTINCT ON (entry) id,entry,hash,vault_commit,kind,file_path,expires_at
		FROM memory_facts WHERE owner=$1 AND space=$2 ORDER BY entry,sequence DESC
	) SELECT f.id,f.entry,f.hash,f.vault_commit,f.file_path,f.expires_at,
		COALESCE(c.topic,''),COALESCE(c.summary,''),COALESCE(c.source_quote_hash,'')
	FROM current f LEFT JOIN memory_candidates c ON c.revision=f.id
	WHERE f.kind<>'forget' AND f.file_path LIKE 'inbox/%' ORDER BY f.file_path,f.entry`, scope.Owner, scope.Space)
	if err != nil {
		return nil, fmt.Errorf("list current memory inbox: %w", err)
	}
	defer rows.Close() //nolint:errcheck // row iteration reports errors
	var out []inboxFact
	for rows.Next() {
		f := inboxFact{revisionFile: revisionFile{Scope: scope}}
		if err := rows.Scan(&f.id, &f.entry, &f.hash, &f.commit, &f.path, &f.expires, &f.topic, &f.summary, &f.quoteHash); err != nil {
			return nil, fmt.Errorf("read candidate provenance: %w", err)
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate inbox facts: %w", err)
	}
	return out, nil
}

func tidyCandidate(ctx context.Context, s *Server, f inboxFact, limits mv1.Limits) (string, string, error) {
	req := mv1.StageReq{Scope: f.Scope, Limits: limits}
	switch {
	case f.expires.Valid && !s.clock.Now().Before(f.expires.Time):
		req.Change = mv1.Change{Kind: mv1.Forget, Entry: f.entry}
	case f.quoteHash == f.hash && approvedTopic(f.topic) && !strings.HasPrefix(f.topic, "pinned/"):
		req.Change = mv1.Change{Kind: mv1.Move, Entry: f.entry, To: f.topic, Summary: f.summary}
	}
	if req.Kind != "" {
		applied, err := applyMaintenance(ctx, s, req, f.id)
		if applied {
			return "", req.Kind, nil
		}
		if err != nil && (req.Kind == mv1.Forget || herrors.CodeOf(err) != herrors.CodeInvalid) {
			return "", "", err
		}
	}
	if err := s.db.QueryRowContext(ctx, `SELECT vault_commit FROM memory_facts WHERE id=$1`, f.id).Scan(&f.commit); err != nil {
		return "", "", fmt.Errorf("resolve current candidate objects: %w", err)
	}
	line, err := s.vault.readVaultRevision(f.revisionFile)
	return line + " [" + f.entry + "]", "", err
}

func checkTidyBudget(s *Server, scope mv1.Scope, limits mv1.Limits) error {
	files, err := s.vault.publishedFiles(scope)
	if err != nil {
		return err
	}
	budget := vaultBudget{File: limits.File, Vault: limits.Vault, Pinned: limits.Pinned}
	if err := budget.Check(files); err != nil {
		return herrors.Wrap(herrors.CodeInvalid, "err.memory-budget", err)
	}
	return nil
}

func applyMaintenance(ctx context.Context, s *Server, r mv1.StageReq, expected string) (bool, error) {
	key := rand.Text()
	r.Job, r.Run = "memory-tidy", key
	p, err := s.stage(ctx, r, key)
	if err != nil {
		return false, err
	}
	if p.BaseRevision != expected {
		return false, staleWrite
	}
	_, err = s.publish(ctx, mv1.PublishReq{Scope: r.Scope, Job: r.Job, Proposal: p.ID,
		Hash: p.Hash, Approval: key, StartBy: s.clock.Now().Add(mv1.StartWithin).Unix()}, key)
	return err == nil, err
}

func lintFacts(snap *memorySnapshot) (duplicates, conflicts []string) {
	seen := map[string]string{}
	for _, fact := range snap.facts {
		e := fact.evidence
		line := strings.Join(strings.Fields(strings.ToLower(strings.TrimRight(e.Text, ".!?"))), " ")
		if path, ok := seen[line]; ok {
			duplicates = append(duplicates, path+" → "+e.Path)
		}
		seen[line] = e.Path
	}
	for line, path := range seen {
		positive := withoutNegation(line)
		if opposite, ok := seen[positive]; ok && positive != line {
			conflicts = append(conflicts, path+" ↔ "+opposite)
		}
	}
	slices.Sort(duplicates)
	slices.Sort(conflicts)
	return slices.Compact(duplicates), slices.Compact(conflicts)
}

func withoutNegation(line string) string {
	for _, word := range []string{"not", "never", "не", "никогда"} {
		padded := " " + line + " "
		if next := strings.Replace(padded, " "+word+" ", " ", 1); next != padded {
			return strings.TrimSpace(next)
		}
	}
	return line
}
