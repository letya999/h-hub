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
	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/store"
)

const platformSkill = "hhub-platform"

type skillSpace struct {
	id     string
	files  *workspaceStorage
	volume string
}

type storedSkill struct {
	entry thv1.SkillEntry
	tree  skillTree
}

func ensureSkillStore(ctx context.Context, db *sql.DB, space skillSpace, root *os.Root) error {
	return store.ExecTransaction(ctx, db, func(tx *sql.Tx) error { //nolint:wrapcheck // keep typed skill refusals
		var raw []byte
		if err := tx.QueryRowContext(ctx, `INSERT INTO skill_imports(space,sources) VALUES($1,'{}')
        ON CONFLICT(space) DO UPDATE SET space=excluded.space RETURNING sources`, space.id).Scan(&raw); err != nil {
			return fmt.Errorf("lock skill import: %w", err)
		}
		if string(raw) == "false" {
			return herrors.New(herrors.CodeNotFound, "err.not-found")
		}
		if string(raw) != "null" {
			if err := importSpaceSkills(ctx, tx, space, root, raw); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE skill_imports SET sources='null' WHERE space=$1`, space.id); err != nil {
				return fmt.Errorf("record skill import: %w", err)
			}
		}
		return installConnectorSkill(ctx, tx, space)
	})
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

func installConnectorSkill(ctx context.Context, tx *sql.Tx, space skillSpace) error {
	const name = "hhub-connectors"
	doc, err := platformFS.ReadFile("platform/skills/" + name + "/" + thv1.SkillFile)
	if err != nil {
		return fmt.Errorf("read connector skill: %w", err)
	}
	item, err := newStoredSkill(name, "platform", skillTree{thv1.SkillFile: doc})
	if err != nil {
		return err
	}
	var installed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM skill_selections
		WHERE space=$1 AND name=$2 AND origin='platform' AND revision=$3)`, space.id, name, item.entry.Revision).Scan(&installed); err != nil {
		return fmt.Errorf("inspect connector skill: %w", err)
	}
	if installed {
		return nil
	}
	return publishStoredSkill(ctx, tx, space, item)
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
	raw, err := readWorkspaceSkillFile(root, file, thv1.MaxSkillDocument)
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
	if err := saveSkillRevision(ctx, tx, space, item); err != nil {
		return err
	}
	return selectSkillRevision(ctx, tx, space.id, item.entry)
}

func installInitialSkill(ctx context.Context, tx *sql.Tx, space skillSpace, name string, tree skillTree) error {
	record, err := newStoredSkill(name, "platform", tree)
	if err != nil {
		return err
	}
	return publishStoredSkill(ctx, tx, space, record)
}

func newStoredSkill(name, origin string, tree skillTree) (storedSkill, error) {
	entry, err := thv1.InspectSkill(name, tree, strings.HasPrefix(origin, "harness-"))
	entry.Origin = origin
	return storedSkill{entry: entry, tree: tree}, err //nolint:wrapcheck // preserve package inspection errors
}

func saveSkillRevision(ctx context.Context, tx *sql.Tx, space skillSpace, item storedSkill) error {
	root, err := openSkillSpace(space.volume, space.id, true)
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // publication syncs the durable files
	if err := saveSkillRevisionFiles(root, item.entry.Revision, item.tree); err != nil {
		return err
	}
	return insertSkillMetadata(ctx, tx, space.id, item)
}

func insertSkillMetadata(ctx context.Context, tx *sql.Tx, space string, item storedSkill) error {
	raw, err := json.Marshal(item.tree)
	if err != nil {
		return fmt.Errorf("encode skill tree: %w", err)
	}
	meta, err := json.Marshal(item.entry.SkillMetadata)
	if err != nil {
		return fmt.Errorf("encode skill metadata: %w", err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO skill_revisions(space,name,origin,revision,metadata,content,file_digest,search)
       VALUES($1,$2,$3,$4,$5,$6,$4,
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

func effectiveSkill(ctx context.Context, db skillQueryer, space skillSpace, name string) (storedSkill, error) {
	return readStoredSkill(space, db.QueryRowContext(ctx, `SELECT r.metadata,r.revision,r.origin
		FROM visible_skill_revisions r WHERE r.space=$1 AND r.name=$2`, space.id, name))
}

func readStoredSkill(space skillSpace, row *sql.Row) (storedSkill, error) {
	item, err := scanSkillEntry(row)
	if err != nil {
		return item, err
	}
	root, err := openSkillSpace(space.volume, space.id, false)
	if err != nil {
		return item, err
	}
	defer root.Close() //nolint:errcheck // read-only directory
	item.tree, err = readSkillRevisionFiles(root, item.entry.Revision)
	return item, err
}

func scanSkillEntry(row *sql.Row) (storedSkill, error) {
	var item storedSkill
	var metadata []byte
	if err := row.Scan(&metadata, &item.entry.Revision, &item.entry.Origin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return item, herrors.New(herrors.CodeNotFound, "err.not-found")
		}
		return item, fmt.Errorf("get skill revision: %w", err)
	}
	if err := json.Unmarshal(metadata, &item.entry.SkillMetadata); err != nil {
		return item, fmt.Errorf("decode skill metadata: %w", err)
	}
	return item, nil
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
	out, err = loadSkillResource(ctx, s, req)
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
	if !auth.CanAct(auth.Scope{Owner: scope.Owner}, auth.Scope{Owner: spec.owner}) {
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
