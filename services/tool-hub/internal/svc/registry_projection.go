package svc

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"strings"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/store"
	"github.com/letya999/h-hub/shared/workspacefs"
)

const registrySkillDir = "skills"

func ensureRegistrySpace(s *Server, ctx context.Context, space string) error {
	skillWrites.Lock()
	defer skillWrites.Unlock()
	var seed string
	if err := s.db.QueryRowContext(ctx, `SELECT coalesce(
		(SELECT sources::text FROM skill_imports WHERE space=$1), '{}')`, space).Scan(&seed); err != nil {
		return fmt.Errorf("inspect skill import: %w", err)
	}
	if seed == "false" {
		return herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	root, err := openRegistryProjection(s, space)
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // directory handle
	if seed != "null" {
		if err := seedRegistrySpace(s, ctx, space, root); err != nil {
			return err
		}
	}
	return reconcileRegistrySkills(ctx, s.db, space, root)
}

func seedRegistrySpace(s *Server, ctx context.Context, space string, root *os.Root) error {
	skills, err := ensureRegistrySkillDir(root)
	if err != nil {
		return err
	}
	defer skills.Close() //nolint:errcheck // directory handle
	return ensureSkillStore(ctx, s.db, skillSpace{id: space, volume: s.deps.SkillProjectionsDir}, skills)
}

func ensureRegistrySkillDir(root *os.Root) (*os.Root, error) {
	if err := workspacefs.RefuseLinks(root, registrySkillDir); err != nil {
		return nil, fmt.Errorf("check skill directory: %w", err)
	}
	if err := root.MkdirAll(registrySkillDir, 0o755); err != nil {
		return nil, fmt.Errorf("create skill directory: %w", workspacefs.IOError(err))
	}
	return workspacefs.OpenNode(root, registrySkillDir) //nolint:wrapcheck // preserve the rooted directory refusal
}

func reconcileRegistrySkills(ctx context.Context, db *sql.DB, space string, root *os.Root) error {
	rows, err := db.QueryContext(ctx, `SELECT name,revision FROM visible_skill_revisions WHERE space=$1 ORDER BY name`, space)
	if err != nil {
		return fmt.Errorf("find selected skills: %w", err)
	}
	visible, err := scanSkillSelections(rows)
	if err != nil {
		return err
	}
	return reconcileSkillView(root, visible)
}

func scanSkillSelections(rows *sql.Rows) (map[string]string, error) {
	defer rows.Close() //nolint:errcheck // read-only cursor
	visible := make(map[string]string)
	for rows.Next() {
		var name, revision string
		if err := rows.Scan(&name, &revision); err != nil {
			return nil, fmt.Errorf("scan selected skill: %w", err)
		}
		if !thv1.ValidSkillName(name) || !thv1.ValidSkillRevision(revision) {
			return nil, fileRefusal("err.skill-format")
		}
		visible[name] = revision
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read selected skills: %w", err)
	}
	return visible, nil
}

func reconcileSkillView(root *os.Root, visible map[string]string) error {
	skills, err := ensureRegistrySkillDir(root)
	if err != nil {
		return err
	}
	defer skills.Close() //nolint:errcheck // directory handle
	for name, revision := range visible {
		if err := publishSkillView(root, name, revision); err != nil {
			return err
		}
	}
	return removeUnselectedSkillProjections(skills, visible)
}

func removeUnselectedSkillProjections(root *os.Root, visible map[string]string) error {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return fmt.Errorf("list projected skills: %w", workspacefs.IOError(err))
	}
	for _, entry := range entries {
		name := entry.Name()
		if visible[name] == "" && (thv1.ValidSkillName(name) || strings.HasPrefix(name, ".hhub-stage-")) {
			if err := root.RemoveAll(name); err != nil {
				return fmt.Errorf("remove unselected skill: %w", workspacefs.IOError(err))
			}
		}
	}
	return nil
}

// RestoreSkillViews rebuilds the runtime view before serving the existing registry.
func RestoreSkillViews(ctx context.Context, db *sql.DB, volume string) error {
	rows, err := db.QueryContext(ctx, `SELECT space FROM skill_imports
		WHERE sources='null' ORDER BY space`)
	if err != nil {
		return fmt.Errorf("find imported skill spaces: %w", err)
	}
	spaces, err := scanImportedSpaces(rows)
	if err != nil {
		return err
	}
	for _, space := range spaces {
		if err := rebuildSkillView(ctx, db, volume, space); err != nil {
			return fmt.Errorf("rebuild skill view for %s: %w", space, err)
		}
	}
	_, err = db.ExecContext(ctx, `UPDATE fsm.outbox SET done_at=now()
		WHERE kind='space' AND topic='project-skill' AND done_at IS NULL`)
	if err != nil {
		return fmt.Errorf("complete migrated skill projections: %w", err)
	}
	return nil
}

func scanImportedSpaces(rows *sql.Rows) ([]string, error) {
	return store.CollectRows(rows, nil, func(row store.RowScanner) (string, error) { //nolint:wrapcheck // CollectRows supplies database context.
		var space string
		err := row.Scan(&space)
		return space, err //nolint:wrapcheck // CollectRows wraps the scan error.
	})
}

func rebuildSkillView(ctx context.Context, db *sql.DB, volume, space string) error {
	root, err := openSkillSpace(volume, space, true)
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // directory handle
	skills, err := ensureRegistrySkillDir(root)
	if err != nil {
		return err
	}
	defer skills.Close() //nolint:errcheck // directory handle
	if err := ensureSkillStore(ctx, db, skillSpace{id: space, volume: volume}, skills); err != nil {
		return err
	}
	return reconcileRegistrySkills(ctx, db, space, root)
}
