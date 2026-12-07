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
	"time"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

type purgeFact struct{ Entry, ID, Path, Hash, Commit string }

func prepareSourcePurge(ctx context.Context, tx *sql.Tx, p *proposal) error {
	kind, source, _ := mv1.SourceSelector(p.Source)
	if kind == "conversation" {
		if err := checkKnownConversationOrigins(ctx, tx, p.Scope); err != nil {
			return err
		}
	}
	facts, err := affectedFacts(ctx, tx, p.Scope, kind, source)
	if err != nil {
		return err
	}
	plan, err := json.Marshal(facts)
	if err != nil {
		return fmt.Errorf("encode source purge plan: %w", err)
	}
	p.Text, p.Entry = string(plan), p.ID
	return nil
}

func checkKnownConversationOrigins(ctx context.Context, tx *sql.Tx, scope mv1.Scope) error {
	var unknown bool
	if err := tx.QueryRowContext(ctx, `WITH current AS (
		SELECT DISTINCT ON (entry) entry,kind,source_conversation FROM memory_facts
		WHERE owner=$1 AND space=$2 ORDER BY entry,sequence DESC
	) SELECT EXISTS(SELECT 1 FROM current WHERE kind<>'forget' AND source_conversation='')`, scope.Owner, scope.Space).Scan(&unknown); err != nil {
		return fmt.Errorf("check conversation provenance: %w", err)
	}
	if unknown {
		return herrors.New(herrors.CodeConflict, "err.memory-source-origin")
	}
	return nil
}

func affectedFacts(ctx context.Context, tx *sql.Tx, scope mv1.Scope, kind, source string) ([]purgeFact, error) {
	rows, err := tx.QueryContext(ctx, `WITH current AS (
		SELECT DISTINCT ON (entry) id,entry,kind,file_path,hash,vault_commit FROM memory_facts
		WHERE owner=$1 AND space=$2 ORDER BY entry,sequence DESC
	) SELECT c.entry,c.id,c.file_path,c.hash,c.vault_commit FROM current c
	WHERE c.kind<>'forget' AND EXISTS(SELECT 1 FROM memory_facts f WHERE f.owner=$1 AND f.space=$2
	AND f.entry=c.entry AND (($3='run' AND f.run=$4) OR ($3='conversation' AND f.source_conversation=$4)))
	ORDER BY c.file_path,c.entry`, scope.Owner, scope.Space, kind, source)
	if err != nil {
		return nil, fmt.Errorf("list facts derived from memory source: %w", err)
	}
	defer rows.Close() //nolint:errcheck // row iteration reports errors
	var facts []purgeFact
	for rows.Next() {
		var f purgeFact
		if err := rows.Scan(&f.Entry, &f.ID, &f.Path, &f.Hash, &f.Commit); err != nil {
			return nil, fmt.Errorf("read source purge fact: %w", err)
		}
		facts = append(facts, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate source purge facts: %w", err)
	}
	return facts, nil
}

func purgePlan(p proposal) ([]purgeFact, error) {
	var facts []purgeFact
	if err := json.Unmarshal([]byte(p.Text), &facts); err != nil {
		return nil, fmt.Errorf("decode exact source purge plan: %w", err)
	}
	return facts, nil
}

func previewPurge(p proposal, out mv1.Proposal, readRevision func(revisionFile) (string, error)) (mv1.Proposal, error) {
	out.After, out.Path = "", p.Source
	facts, err := purgePlan(p)
	if err != nil {
		return out, err
	}
	var body strings.Builder
	for i, f := range facts {
		r := revisionFile{Scope: p.Scope, id: f.ID, entry: f.Entry, path: f.Path, hash: f.Hash, commit: f.Commit}
		line, err := readRevision(r)
		if err != nil {
			return out, err
		}
		item := "\n" + revisionPath(r) + "\n- " + line + "\n"
		if body.Len()+len(item) > 3200 {
			out.OtherFacts = len(facts) - i
			break
		}
		body.WriteString(item)
	}
	out.Before = strings.TrimSpace(body.String())
	return out, nil
}

func applySourcePurge(v *vaultStorage, p proposal, at time.Time) (_ vaultHead, retErr error) {
	facts, err := purgePlan(p)
	if err != nil {
		return vaultHead{}, err
	}
	if len(facts) == 0 {
		return v.currentVaultHead(p.Scope)
	}
	repo, err := v.scopedVault(p.Scope)
	if err != nil {
		return vaultHead{}, err
	}
	defer func() { retErr = errors.Join(retErr, repo.Close()) }()
	head, err := repo.Head()
	if err != nil {
		return vaultHead{}, err
	}
	if head.Operation != p.ID {
		files, err := repo.Files(head, vaultReadBudget)
		if err != nil {
			return vaultHead{}, err
		}
		edits, err := purgeEdits(files, facts)
		if err != nil {
			return vaultHead{}, err
		}
		head, err = repo.Apply(vaultOperation{ID: p.ID, At: at, Edits: edits}, vaultReadBudget)
		if err != nil {
			return vaultHead{}, err
		}
	}
	return v.eraseHistory(p, head, at)
}

func purgeEdits(files map[string]string, facts []purgeFact) ([]vaultEdit, error) {
	changes := map[string]vaultEdit{}
	for _, fact := range facts {
		r := revisionFile{entry: fact.Entry, path: fact.Path, hash: fact.Hash}
		path := revisionPath(r)
		edit, ok := changes[path]
		if !ok {
			edit = vaultEdit{Path: path, Body: files[path], Base: vaultBlob(files[path])}
		}
		if _, err := revisionText(edit.Body, r); err != nil {
			return nil, err
		}
		if fact.Path != "" {
			var err error
			edit.Body, err = changeFact(edit.Body, fact.Hash, "")
			if err != nil {
				return nil, err
			}
		} else {
			edit.Body = ""
		}
		changes[path] = edit
	}
	edits := make([]vaultEdit, 0, len(changes))
	for _, path := range slices.Sorted(maps.Keys(changes)) {
		edits = append(edits, changes[path])
	}
	return edits, nil
}

func commitPurge(ctx context.Context, tx *sql.Tx, p proposal, commit string) error {
	kind, source, _ := mv1.SourceSelector(p.Source)
	if _, err := tx.ExecContext(ctx, `INSERT INTO memory_erasures(owner,space,run_hash,line_hash,operation)
		VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, p.Owner, p.Space, digest(source), kind, p.ID); err != nil {
		return fmt.Errorf("seal forgotten source provenance: %w", err)
	}
	facts, err := purgePlan(p)
	if err != nil {
		return err
	}
	entries := make([]string, len(facts))
	for i, f := range facts {
		entries[i] = f.Entry
	}
	if err := recordErasureFacts(ctx, tx, p, entries); err != nil {
		return err
	}
	for _, f := range facts {
		forgotten := p
		forgotten.Kind, forgotten.Entry, forgotten.Path, forgotten.Text = mv1.Forget, f.Entry, f.Path, ""
		forgotten.ID = digest(p.ID + ":" + f.Entry)
		if err := insertMemoryFact(ctx, tx, forgotten, commit); err != nil {
			return err
		}
	}
	return repointFacts(ctx, tx, p, commit)
}
