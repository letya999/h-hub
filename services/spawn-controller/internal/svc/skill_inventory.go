package svc

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const skillCatalogQuery = `
WITH matched AS (
    SELECT name, metadata->>'description' AS description, revision, origin,
        CASE WHEN name=$2 THEN 0 WHEN starts_with(name,$2) THEN 1
             WHEN strpos(lower(metadata->>'description'),$2)>0 THEN 2 ELSE 3 END AS priority,
        ts_rank(search, websearch_to_tsquery('simple', $2)) AS rank
    FROM visible_skill_revisions
    WHERE space=$1 AND ($5='' OR origin=$5) AND ($2='' OR strpos(name,$2)>0 OR strpos(lower(metadata->>'description'),$2)>0
                OR search @@ websearch_to_tsquery('simple', $2))
)
SELECT name, description, revision, origin, count(*) OVER ()
FROM matched ORDER BY priority, rank DESC, name LIMIT $3 OFFSET $4
`

func skillInventory(s *Server, ctx context.Context, r sv1.SkillInventoryReq) (sv1.SkillInventoryResp, error) {
	if _, err := skillStoreScope(s, ctx, r); err != nil {
		return sv1.SkillInventoryResp{}, err
	}
	return querySkillInventory(ctx, s.db, r)
}

func skillCapabilities() map[string]string {
	summaries := make(map[string]string, len(catalog))
	for name, entry := range catalog {
		summaries[name] = entry.Summary
	}
	return summaries
}

func querySkillInventory(ctx context.Context, db *sql.DB, r sv1.SkillInventoryReq) (sv1.SkillInventoryResp, error) {
	var out sv1.SkillInventoryResp
	limit, err := skillPageLimit(r)
	if err != nil {
		return out, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, fmt.Errorf("begin catalog snapshot: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // read-only snapshot
	revision, err := visibleSkillRevision(ctx, tx, r.Space)
	if err != nil {
		return out, err
	}
	out.CatalogRevision = revision
	if r.CatalogRevision != "" && r.CatalogRevision != revision {
		return out, herrors.ErrStale
	}
	rows, err := tx.QueryContext(ctx, skillCatalogQuery, r.Space, strings.ToLower(strings.TrimSpace(r.Query)), limit, r.Offset, r.Source)
	if err != nil {
		return out, fmt.Errorf("query skill catalog: %w", err)
	}
	defer rows.Close() //nolint:errcheck // read-only cursor
	out.Packages, out.Total, err = readSkillMetadata(rows)
	if err != nil {
		return out, err
	}
	if r.Offset+len(out.Packages) < out.Total {
		out.NextOffset = r.Offset + len(out.Packages)
	}

	return out, nil
}

func readSkillMetadata(rows *sql.Rows) ([]sv1.SkillEntry, int, error) {
	entries := []sv1.SkillEntry{}
	total := 0
	for rows.Next() {
		var item sv1.SkillEntry
		if err := rows.Scan(&item.Name, &item.Description, &item.Revision, &item.Origin, &total); err != nil {
			return nil, 0, fmt.Errorf("scan skill metadata: %w", err)
		}
		entries = append(entries, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("read skill metadata: %w", err)
	}
	return entries, total, nil
}

func visibleSkillRevision(ctx context.Context, tx *sql.Tx, space string) (string, error) {
	var revision string
	if err := tx.QueryRowContext(ctx, `SELECT md5($1 || ':' || coalesce(string_agg(name||':'||origin||':'||revision,',' ORDER BY name),''))
		FROM visible_skill_revisions WHERE space=$1`, space).Scan(&revision); err != nil {
		return "", fmt.Errorf("compute catalog revision: %w", err)
	}
	return revision, nil
}

func skillPageLimit(r sv1.SkillInventoryReq) (int, error) {
	if len(r.Query) > 256 || r.Offset < 0 || r.Offset > 10000 || r.Limit < 0 || r.Limit > 100 {
		return 0, fileRefusal("err.invalid-arg")
	}
	limit := r.Limit
	if limit == 0 {
		limit = 50
	}
	return limit, nil
}
