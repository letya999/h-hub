package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

func TransferSkillRevisions(ctx context.Context, db *sql.DB, volume string, verifyOnly bool) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin skill file verification: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	if _, err := tx.ExecContext(ctx, "LOCK TABLE skill_revisions IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return 0, fmt.Errorf("lock skill revisions: %w", err)
	}
	count, err := verifyRevisions(ctx, tx, volume, verifyOnly)
	if err != nil {
		return 0, err
	}
	if !verifyOnly {
		if _, err := tx.ExecContext(ctx, "UPDATE skill_revisions SET file_digest=revision WHERE file_digest IS NULL"); err != nil {
			return 0, fmt.Errorf("mark verified skill files: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit skill file verification: %w", err)
	}
	return count, nil
}

func verifyRevisions(ctx context.Context, tx *sql.Tx, volume string, verifyOnly bool) (int, error) {
	rows, err := tx.QueryContext(ctx, `SELECT space, revision, file_digest IS NOT NULL,
		CASE WHEN file_digest IS NULL AND NOT $1 THEN content ELSE NULL END
		FROM skill_revisions ORDER BY space, name, origin, revision`, verifyOnly)
	if err != nil {
		return 0, fmt.Errorf("enumerate skill revisions: %w", err)
	}
	defer rows.Close() //nolint:errcheck // Rows.Err checks iteration
	count := 0
	for rows.Next() {
		var space, revision string
		var verified bool
		var content []byte
		if err := rows.Scan(&space, &revision, &verified, &content); err != nil {
			return 0, fmt.Errorf("scan skill revision: %w", err)
		}
		if verifyOnly && !verified {
			return 0, fmt.Errorf("backup revision %s in space %s lacks file verification", revision, space)
		}
		if err := verifyRevision(volume, space, revision, content); err != nil {
			return 0, fmt.Errorf("space %s, revision %s: %w", space, revision, err)
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("read stored skill revisions: %w", err)
	}
	return count, nil
}

func verifyRevision(volume, space, revision string, content []byte) error {
	root, err := openSkillSpace(volume, space, content != nil)
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // read-only handle, saveSkillRevisionFiles syncs before return
	if content == nil {
		_, err := readSkillRevisionFiles(root, revision)
		return err
	}
	var tree map[string][]byte
	if err := json.Unmarshal(content, &tree); err != nil {
		return fmt.Errorf("decode database skill files: %w", err)
	}
	return saveSkillRevisionFiles(root, revision, tree)
}
