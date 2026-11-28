package svc

import (
	"archive/tar"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/services/spawn-controller/internal/backend"
	herrors "github.com/letya999/h-hub/shared/errors"
)

var harnessSkillRoots = map[string]string{"harness-bundled": "/opt/hermes/skills", "harness-optional": "/opt/hermes/optional-skills"}

func ownerSkillSpace(s *Server, ctx context.Context, requested string) (skillSpace, error) {
	scope, err := idv1.ScopeFrom(ctx)
	if err != nil {
		return skillSpace{}, fmt.Errorf("skill owner scope: %w", err)
	}
	if scope.Space == "" || scope.Space != requested {
		return skillSpace{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	sp, err := getSpace(ctx, s.db, scope.Owner, scope.Space)
	if err != nil {
		return skillSpace{}, err
	}
	doc, err := specPassports(sp)
	if err != nil {
		return skillSpace{}, err
	}
	if !skillMountPresent(doc.Workspace) {
		return skillSpace{}, fileRefusal("err.workspace-outside")
	}
	return skillSpace{id: sp.id, dir: filepath.Join(s.deps.Storage.Projections.Path, workspaceStorage, sp.id)}, nil
}

func skillSource(s *Server, ctx context.Context, r sv1.SkillSourceReq) (sv1.SkillSourceResp, error) {
	var out sv1.SkillSourceResp
	space, err := ownerSkillSpace(s, ctx, r.Space)
	if err != nil {
		return out, err
	}
	if err := ensureSkillStore(s, ctx, space); err != nil {
		return out, err
	}
	if r.Action == "workspace" {
		return ownerSkillChange(s, ctx, space, r)
	}
	if r.Action == "discover" || r.Action == "install" {
		return harnessSkillSource(s, ctx, space, r)
	}
	if r.Action != "harness-off" && r.Action != "harness-on" && !sv1.ValidSkillName(r.Name) {
		return out, fileRefusal("err.invalid-arg")
	}
	return out, mutateSkillSource(s, ctx, space, r)
}

func mutateSkillSource(s *Server, ctx context.Context, space skillSpace, r sv1.SkillSourceReq) error {
	return withSkillSourceTx(s, ctx, func(tx *sql.Tx) error {
		switch r.Action {
		case "harness-on", "harness-off":
			return setHarnessSource(ctx, tx, space, r.Action == "harness-on")
		case "choose", "hide", "reset":
			if r.Name == platformSkill {
				return fileRefusal("err.invalid-arg")
			}
			return chooseSkillSource(ctx, tx, space, r)
		default:
			return fileRefusal("err.invalid-arg")
		}
	})
}

func withSkillSourceTx(s *Server, ctx context.Context, run func(*sql.Tx) error) error {
	skillWrites.Lock()
	defer skillWrites.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin skill source change: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	if err := run(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit skill source change: %w", err)
	}
	return nil
}

func setHarnessSource(ctx context.Context, tx *sql.Tx, space skillSpace, on bool) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO skill_sources(space,harness) VALUES($1,$2)
        ON CONFLICT(space) DO UPDATE SET harness=excluded.harness`, space.id, on); err != nil {
		return fmt.Errorf("set harness skill source: %w", err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT name FROM skill_selections WHERE space=$1 AND origin LIKE 'harness-%'`, space.id)
	if err != nil {
		return fmt.Errorf("list harness skill projections: %w", err)
	}
	names, err := scanSkillNames(rows)
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := projectSelectedSkill(ctx, tx, space, name); err != nil {
			return err
		}
	}
	return nil
}

func scanSkillNames(rows *sql.Rows) ([]string, error) {
	defer rows.Close() //nolint:errcheck // read-only cursor
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan skill name: %w", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read skill names: %w", err)
	}
	return names, nil
}

func chooseSkillSource(ctx context.Context, tx *sql.Tx, space skillSpace, r sv1.SkillSourceReq) error {
	switch r.Action {
	case "reset":
		if _, err := tx.ExecContext(ctx, `DELETE FROM skill_choices WHERE space=$1 AND name=$2`, space.id, r.Name); err != nil {
			return fmt.Errorf("reset skill source: %w", err)
		}
	case "choose", "hide":
		origin := r.Source
		if r.Action == "hide" {
			origin = ""
		} else {
			var exists bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM skill_selections WHERE space=$1 AND name=$2 AND origin=$3)`,
				space.id, r.Name, origin).Scan(&exists); err != nil {
				return fmt.Errorf("resolve skill source: %w", err)
			}
			if !exists {
				return herrors.New(herrors.CodeNotFound, "err.not-found")
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO skill_choices(space,name,origin) VALUES($1,$2,$3)
            ON CONFLICT(space,name) DO UPDATE SET origin=excluded.origin`, space.id, r.Name, origin); err != nil {
			return fmt.Errorf("choose skill source: %w", err)
		}
	}
	return projectSelectedSkill(ctx, tx, space, r.Name)
}

func harnessSkillSource(s *Server, ctx context.Context, space skillSpace, r sv1.SkillSourceReq) (sv1.SkillSourceResp, error) {
	var out sv1.SkillSourceResp
	root, ok := harnessSkillRoots[r.Source]
	if !ok {
		return out, fileRefusal("err.invalid-arg")
	}
	var archive skillTree
	err := backend.ImageSkillArchive(s.deps.Docker, ctx, s.deps.Hermes, root, func(rd io.Reader) error {
		var err error
		archive, err = readHarnessSkillArchive(rd, path.Base(root))
		return err
	})
	if err != nil {
		return out, fmt.Errorf("read image skill archive: %w", err)
	}
	out.Image = s.deps.Hermes
	if r.Action == "install" {
		return installFromArchive(s, ctx, space, r, archive)
	}
	out.Candidates, out.Rejected = listImageSkills(r.Source, archive)
	return out, nil
}

func installFromArchive(s *Server, ctx context.Context, space skillSpace, r sv1.SkillSourceReq, archive skillTree) (sv1.SkillSourceResp, error) {
	var out sv1.SkillSourceResp
	name := path.Base(r.Folder)
	if !sv1.ValidSkillPath(r.Folder) || name == platformSkill {
		return out, fileRefusal("err.invalid-arg")
	}
	tree := packageInArchive(archive, r.Folder)
	if len(tree) == 0 {
		return out, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	item, err := newStoredSkill(name, r.Source, tree)
	if err != nil {
		return out, err
	}
	out.Image = s.deps.Hermes
	out.Candidates = []sv1.SkillCandidate{{Entry: item.entry, Folder: r.Folder}}
	return out, installHarnessSkill(s, ctx, space, item)
}

func listImageSkills(source string, archive skillTree) ([]sv1.SkillCandidate, []string) {
	var found []sv1.SkillCandidate
	var rejected []string
	for _, file := range slices.Sorted(maps.Keys(archive)) {
		if path.Base(file) != sv1.SkillFile {
			continue
		}
		dir := path.Dir(file)
		item, err := newStoredSkill(path.Base(dir), source, packageInArchive(archive, dir))
		if err != nil {
			rejected = append(rejected, dir)
			continue
		}
		found = append(found, sv1.SkillCandidate{Entry: item.entry, Folder: dir})
	}
	return found, rejected
}

func installHarnessSkill(s *Server, ctx context.Context, space skillSpace, skill storedSkill) error {
	return withSkillSourceTx(s, ctx, func(tx *sql.Tx) error {
		return publishStoredSkill(ctx, tx, space, skill)
	})
}

func packageInArchive(archive skillTree, folder string) skillTree {
	tree := skillTree{}
	for file, data := range archive {
		rel, ok := strings.CutPrefix(file, folder+"/")
		if ok {
			tree[rel] = data
		}
	}
	return tree
}

func readHarnessSkillArchive(in io.Reader, root string) (skillTree, error) {
	files := skillTree{}
	tarReader := tar.NewReader(in)
	total := 0
	for {
		h, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read pinned image skills: %w", err)
		}
		rel := harnessTarPath(h, root)
		if rel == "" {
			continue
		}
		if total+int(h.Size) > 32<<20 || len(files) >= 8000 {
			return nil, fileRefusal("err.skill-limit")
		}
		raw, err := io.ReadAll(io.LimitReader(tarReader, h.Size))
		if err != nil {
			return nil, fmt.Errorf("read bundled skill resource: %w", err)
		}
		if _, duplicate := files[rel]; duplicate {
			return nil, fileRefusal("err.skill-format")
		}
		total += len(raw)
		files[rel] = raw
	}
	return files, nil
}

func harnessTarPath(h *tar.Header, root string) string {
	relative, inside := strings.CutPrefix(h.Name, root+"/")
	if !inside || !sv1.ValidSkillPath(relative) || h.Typeflag != tar.TypeReg || h.Size > maxSkillFile {
		return ""
	}
	return relative
}
