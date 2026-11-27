package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const platformSkill = "hhub-platform"

type skillSpace struct{ id, dir string }

type storedSkill struct {
	entry sv1.SkillEntry
	tree  skillTree
}

func skillMountPresent(w WorkspacePassport) bool {
	return slices.ContainsFunc(w.mountNodes(), func(node sv1.WorkspaceNode) bool { return node.Path == ownSkillRoot })
}

func ensureSkillStore(s *Server, ctx context.Context, space skillSpace) error {
	var initialized bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (
        SELECT 1 FROM skill_imports WHERE space=$1 AND sources='null'::jsonb)`, space.id).Scan(&initialized); err != nil {
		return fmt.Errorf("inspect skill import: %w", err)
	}
	if initialized {
		return nil
	}
	skillWrites.Lock()
	defer skillWrites.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin skill import: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	var raw []byte
	if err := tx.QueryRowContext(ctx, `INSERT INTO skill_imports(space,sources) VALUES($1,'{}')
        ON CONFLICT(space) DO UPDATE SET space=excluded.space RETURNING sources`, space.id).Scan(&raw); err != nil {
		return fmt.Errorf("lock skill import: %w", err)
	}
	if string(raw) != "null" {
		if err := importSpaceSkills(ctx, tx, space, raw); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE skill_imports SET sources='null' WHERE space=$1`, space.id); err != nil {
			return fmt.Errorf("record skill import: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit skill import: %w", err)
	}
	return nil
}

func importSpaceSkills(ctx context.Context, tx *sql.Tx, space skillSpace, raw []byte) error {
	var sources skillSources
	if err := json.Unmarshal(raw, &sources); err != nil {
		return fmt.Errorf("import old layer skills: %w", err)
	}
	doc, err := platformFS.ReadFile("platform/skills/" + platformSkill + "/" + sv1.SkillFile)
	if err != nil {
		return fmt.Errorf("read platform skill: %w", err)
	}
	sources[platformSkill] = map[string]string{sv1.SkillFile: string(doc)}
	dir := filepath.Join(space.dir, strings.TrimPrefix(ownSkillRoot, "/"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return workspaceIO(err)
	}
	for _, name := range slices.Sorted(maps.Keys(sources)) {
		if err := installInitialSkill(ctx, tx, space, name, sourceTree(sources[name])); err != nil {
			return fmt.Errorf("import layer skill %s: %w", name, err)
		}
	}
	return importFlatSkills(ctx, tx, space)
}

func importFlatSkills(ctx context.Context, tx *sql.Tx, space skillSpace) error {
	root, err := openWorkspaceNode(space.dir, "skills")
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // read-only directory handle
	files, err := boundedDirectory(root, ".")
	if err != nil {
		return err
	}
	for _, file := range files {
		if !flatSkillFile(file) {
			continue
		}
		if err := installFlatSkill(ctx, tx, space, root, file.Name()); err != nil {
			return err
		}

	}
	return nil
}

func installFlatSkill(ctx context.Context, tx *sql.Tx, space skillSpace, root *os.Root, file string) error {
	name := strings.TrimSuffix(file, ".md")
	raw, err := skillReadFile(root, file, maxSkillDoc+1)
	if err != nil {
		return err
	}
	doc, err := wrapSkillText(name, string(raw))
	if err != nil {
		return err
	}
	item, err := newStoredSkill(name, "own", skillTree{sv1.SkillFile: []byte(doc)})
	if err != nil {
		return fmt.Errorf("import own skill %s: %w", name, err)
	}
	return publishStoredSkill(ctx, tx, space, item)
}

func publishStoredSkill(ctx context.Context, tx *sql.Tx, space skillSpace, item storedSkill) error {
	if err := saveSkillRevision(ctx, tx, space.id, item); err != nil {
		return err
	}
	if err := selectSkillRevision(ctx, tx, space.id, item.entry); err != nil {
		return err
	}
	return projectSelectedSkill(ctx, tx, space, item.entry.Name)
}

func installInitialSkill(ctx context.Context, tx *sql.Tx, space skillSpace, name string, tree skillTree) error {
	record, err := newStoredSkill(name, "platform", tree)
	if err != nil {
		return err
	}
	return publishStoredSkill(ctx, tx, space, record)
}

func newStoredSkill(name, origin string, tree skillTree) (storedSkill, error) {
	entry, err := skillEntryFrom(name, tree, strings.HasPrefix(origin, "harness-"))
	entry.Origin = origin
	return storedSkill{entry: entry, tree: tree}, err
}

func saveSkillRevision(ctx context.Context, tx *sql.Tx, space string, item storedSkill) error {
	raw, err := json.Marshal(item.tree)
	if err != nil {
		return fmt.Errorf("encode skill tree: %w", err)
	}
	meta, err := json.Marshal(item.entry.SkillMetadata)
	if err != nil {
		return fmt.Errorf("encode skill metadata: %w", err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO skill_revisions(space,name,origin,revision,metadata,content,search)
       VALUES($1,$2,$3,$4,$5,$6,
       setweight(to_tsvector('simple',$2),'A') ||
       setweight(to_tsvector('simple',$5::jsonb->>'description'),'B') ||
       setweight(to_tsvector('simple',$7),'C'))
       ON CONFLICT DO NOTHING`, space, item.entry.Name, item.entry.Origin, item.entry.Revision, meta, raw,
		strings.ToValidUTF8(string(item.tree[sv1.SkillFile])+" "+strings.Join(slices.Sorted(maps.Keys(item.tree)), " "), ""))
	if err != nil {
		return fmt.Errorf("save skill revision: %w", err)
	}
	return nil
}

func selectSkillRevision(ctx context.Context, tx *sql.Tx, space string, item sv1.SkillEntry) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO skill_selections(space,name,origin,revision) VALUES($1,$2,$3,$4)
        ON CONFLICT (space,name,origin) DO UPDATE SET revision=excluded.revision`, space, item.Name, item.Origin, item.Revision); err != nil {
		return fmt.Errorf("select skill revision: %w", err)
	}
	return nil
}

type skillQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func effectiveSkill(ctx context.Context, db skillQueryer, space, name string) (storedSkill, error) {
	return scanStoredSkill(db.QueryRowContext(ctx, `SELECT r.metadata,r.revision,r.origin,r.content
        FROM visible_skill_revisions r WHERE r.space=$1 AND r.name=$2`, space, name))
}

func scanStoredSkill(row *sql.Row) (storedSkill, error) {
	var item storedSkill
	var metadata, data []byte
	if err := row.Scan(&metadata, &item.entry.Revision, &item.entry.Origin, &data); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return item, herrors.New(herrors.CodeNotFound, "err.not-found")
		}
		return item, fmt.Errorf("get skill revision: %w", err)
	}
	if err := json.Unmarshal(metadata, &item.entry.SkillMetadata); err != nil {
		return item, fmt.Errorf("decode skill metadata: %w", err)
	}
	if err := json.Unmarshal(data, &item.tree); err != nil {
		return item, fmt.Errorf("decode skill tree: %w", err)
	}
	return item, nil
}

func syncSkillProjection(ctx context.Context, db skillQueryer, space skillSpace, name string) error {
	item, err := effectiveSkill(ctx, db, space.id, name)
	if err != nil && herrors.CodeOf(err) != herrors.CodeNotFound {
		return err
	}
	root, openErr := os.OpenRoot(space.dir)
	if openErr != nil {
		return workspaceIO(openErr)
	}
	defer root.Close() //nolint:errcheck // directory handle
	slot := path.Join("skills", name)
	if err != nil {
		if err := root.RemoveAll(slot); err != nil {
			return workspaceIO(err)
		}
		return nil
	}
	return publishSkillTree(root, slot, item.tree, item.entry.Revision)
}

func skillResource(s *Server, ctx context.Context, req sv1.SkillResourceReq) (sv1.SkillResourceResp, error) {
	var out sv1.SkillResourceResp
	if _, err := skillStoreScope(s, ctx, req.SkillInventoryReq); err != nil {
		return out, err
	}
	if err := validateSkillResource(req.SkillResource); err != nil {
		return out, err
	}
	var err error
	out, err = loadSkillResource(ctx, s.db, req)
	if req.Name == platformSkill && req.Path == "" {
		out.Capabilities = skillCapabilities()
	}
	return out, err
}

func readSkillResource(item storedSkill, req sv1.SkillResourceReq) (sv1.SkillResourceResp, error) {
	out := sv1.SkillResourceResp{Root: path.Join(sv1.SkillWorkspace, item.entry.Name), Entry: item.entry}
	if req.Path == "" {
		out.Data = item.tree[sv1.SkillFile]
		out.Files = slices.Sorted(maps.Keys(item.tree))
		return out, nil
	}
	if !sv1.ValidSkillPath(req.Path) || req.Revision == "" {
		return out, fileRefusal("err.invalid-arg")
	}
	data, ok := item.tree[req.Path]
	if !ok || req.SkillResource.Offset > len(data) {
		return out, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	const chunk = 48 << 10
	end := min(req.SkillResource.Offset+chunk, len(data))
	out.Data = data[req.SkillResource.Offset:end]
	if end < len(data) {
		out.NextOffset = end
	}
	return out, nil
}

func treeAtPath(root *os.Root, source string) (skillTree, error) {
	if err := refuseLinks(root, source); err != nil {
		return nil, err
	}
	info, err := root.Lstat(source)
	if err != nil {
		return nil, workspaceIO(err)
	}
	if info.IsDir() {
		return readSkillDirectory(root, source)
	}
	if !info.Mode().IsRegular() || !strings.HasSuffix(source, ".zip") {
		return nil, fileRefusal("err.skill-format")
	}
	raw, err := skillReadFile(root, source, maxSkillTree+1)
	if err != nil {
		return nil, err
	}
	return unzipSkill(raw)
}

func readSkillDirectory(root *os.Root, source string) (skillTree, error) {
	pack, err := root.OpenRoot(source)
	if err != nil {
		return nil, workspaceIO(err)
	}
	defer pack.Close() //nolint:errcheck // read-only directory handle
	return readSkillTree(pack)
}

func skillStoreScope(s *Server, ctx context.Context, scope sv1.SkillInventoryReq) (skillSpace, error) {
	var out skillSpace
	dir, workspace, err := workspaceScope(s, ctx, scope)
	if err != nil {
		return out, err
	}
	if !skillMountPresent(workspace) {
		return out, fileRefusal("err.workspace-outside")
	}
	out = skillSpace{id: scope.Space, dir: dir}
	return out, ensureSkillStore(s, ctx, out)
}

func validateSkillResource(r sv1.SkillResource) error {
	if !sv1.ValidSkillName(r.Name) || r.Offset < 0 {
		return fileRefusal("err.invalid-arg")
	}
	if r.Path == "" {
		return nil
	}
	if !sv1.ValidSkillPath(r.Path) || r.Revision == "" {
		return fileRefusal("err.invalid-arg")
	}
	return nil
}

func flatSkillFile(file fs.DirEntry) bool {
	name, ok := strings.CutSuffix(file.Name(), ".md")
	return ok && file.Type().IsRegular() && editableSkillName(name)
}
