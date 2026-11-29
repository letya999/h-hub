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
	"slices"
	"strings"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const platformSkill = "hhub-platform"

type skillSpace struct {
	id    string
	files *workspaceStorage
}

type storedSkill struct {
	entry thv1.SkillEntry
	tree  skillTree
}

func ensureSkillStore(ctx context.Context, db *sql.DB, space string, root *os.Root) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin skill import: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	var raw []byte
	if err := tx.QueryRowContext(ctx, `INSERT INTO skill_imports(space,sources) VALUES($1,'{}')
        ON CONFLICT(space) DO UPDATE SET space=excluded.space RETURNING sources`, space).Scan(&raw); err != nil {
		return fmt.Errorf("lock skill import: %w", err)
	}
	if string(raw) == "false" {
		return herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if string(raw) != "null" {
		if err := importSpaceSkills(ctx, tx, skillSpace{id: space}, root, raw); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE skill_imports SET sources='null' WHERE space=$1`, space); err != nil {
			return fmt.Errorf("record skill import: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit skill import: %w", err)
	}
	return nil
}

func purgeRegistrySpace(ctx context.Context, tx *sql.Tx, space string) error {
	for _, table := range []string{"skill_change_receipts", "skill_choices", "skill_sources", "skill_selections", "skill_revisions"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE space=$1", space); err != nil {
			return fmt.Errorf("purge %s: %w", table, err)
		}
	}
	// A late request which resolved the policy before deletion must not seed the space again.
	if _, err := tx.ExecContext(ctx, `INSERT INTO skill_imports(space,sources) VALUES($1,'false')
	    ON CONFLICT(space) DO UPDATE SET sources=excluded.sources`, space); err != nil {
		return fmt.Errorf("retire skill space: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE fsm.outbox SET done_at=now()
	    WHERE kind=$1 AND topic=$2 AND machine_id=$3 AND done_at IS NULL`, skillProjectionKind, skillProjectionTopic, space); err != nil {
		return fmt.Errorf("settle removed skill space effects: %w", err)
	}
	return nil
}

func importSpaceSkills(ctx context.Context, tx *sql.Tx, space skillSpace, root *os.Root, raw []byte) error {
	sources, err := thv1.DecodeSkillSeeds(raw)
	if err != nil {
		return fmt.Errorf("import old layer skills: %w", err)
	}
	doc, err := platformFS.ReadFile("platform/skills/" + platformSkill + "/" + thv1.SkillFile)
	if err != nil {
		return fmt.Errorf("read platform skill: %w", err)
	}
	sources[platformSkill] = map[string][]byte{thv1.SkillFile: doc}
	for _, name := range slices.Sorted(maps.Keys(sources)) {
		if err := installInitialSkill(ctx, tx, space, name, sources[name]); err != nil {
			return fmt.Errorf("import layer skill %s: %w", name, err)
		}
	}
	return importFlatSkills(ctx, tx, space, root)
}

func importFlatSkills(ctx context.Context, tx *sql.Tx, space skillSpace, root *os.Root) error {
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
	raw, err := readWorkspaceSkillFile(root, file, maxSkillDoc)
	if err != nil {
		return err
	}
	doc, err := thv1.WrapSkillText(name, string(raw))
	if err != nil {
		return fmt.Errorf("wrap imported skill %s: %w", name, err)
	}
	item, err := newStoredSkill(name, "own", skillTree{thv1.SkillFile: []byte(doc)})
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
		strings.ToValidUTF8(string(item.tree[thv1.SkillFile])+" "+strings.Join(slices.Sorted(maps.Keys(item.tree)), " "), ""))
	if err != nil {
		return fmt.Errorf("save skill revision: %w", err)
	}
	return nil
}

func selectSkillRevision(ctx context.Context, tx *sql.Tx, space string, item thv1.SkillEntry) error {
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

func syncSkillProjection(ctx context.Context, db skillQueryer, space string, name string, root *os.Root) error {
	item, err := effectiveSkill(ctx, db, space, name)
	if err != nil && herrors.CodeOf(err) != herrors.CodeNotFound {
		return err
	}
	if err != nil {
		if err := root.RemoveAll(name); err != nil {
			return workspaceIO(err)
		}
		return nil
	}
	return publishSkillTree(root, name, item.tree, item.entry.Revision)
}

func registrySkillResource(s *Server, ctx context.Context, req thv1.SkillResourceReq) (thv1.SkillResourceResp, error) {
	var out thv1.SkillResourceResp
	spec, err := registrySkillScope(s, ctx, req.SkillInventoryReq)
	if err != nil {
		return out, err
	}
	if err := validateSkillResource(req.SkillResource); err != nil {
		return out, err
	}
	out, err = loadSkillResource(ctx, s.db, req)
	if req.Name == platformSkill && req.Path == "" {
		out.Capabilities = spec.capabilities
	}
	return out, err
}

func readSkillResource(item storedSkill, req thv1.SkillResourceReq) (thv1.SkillResourceResp, error) {
	out := thv1.SkillResourceResp{Root: path.Join(thv1.SkillWorkspace, item.entry.Name), Entry: item.entry}
	if req.Path == "" {
		out.Data = item.tree[thv1.SkillFile]
		out.Files = slices.Sorted(maps.Keys(item.tree))
		return out, nil
	}
	if !thv1.ValidSkillPath(req.Path) || req.Revision == "" {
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

func registrySkillScope(s *Server, ctx context.Context, scope thv1.SkillInventoryReq) (specView, error) {
	var out specView
	if scope.Owner == "" || scope.Digest == "" || !sv1.ValidWorkspaceSpace(scope.Space) {
		return out, fileRefusal("err.missing-input")
	}
	spec, digest, err := s.spec(ctx, scope.Space)
	if err != nil {
		return out, err
	}
	if spec.owner != scope.Owner {
		return out, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if scope.Digest != digest {
		return out, herrors.ErrStale
	}
	if err := requireSkillMount(spec.Workspace); err != nil {
		return out, err
	}
	return spec, ensureRegistrySpace(s, ctx, scope.Space)
}

func requireSkillMount(w sv1.WorkspacePolicy) error {
	if err := w.Validate(); err != nil {
		return fmt.Errorf("workspace policy: %w", err)
	}
	if !slices.ContainsFunc(w.Layout.Nodes, func(n sv1.WorkspaceNode) bool { return n.Path == sv1.WorkspaceSkillRoot }) {
		return fileRefusal("err.workspace-outside")
	}
	return nil
}

func validateSkillResource(r thv1.SkillResource) error {
	if !thv1.ValidSkillName(r.Name) || r.Offset < 0 {
		return fileRefusal("err.invalid-arg")
	}
	if r.Path == "" {
		return nil
	}
	if !thv1.ValidSkillPath(r.Path) || r.Revision == "" {
		return fileRefusal("err.invalid-arg")
	}
	return nil
}

func flatSkillFile(file fs.DirEntry) bool {
	name, ok := strings.CutSuffix(file.Name(), ".md")
	return ok && file.Type().IsRegular() && editableSkillName(name)
}
