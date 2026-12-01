package svc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/mcpworker"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type connectorArgs struct {
	Query  string `json:"query"`
	Recipe string `json:"recipe"`
	Target string `json:"target"`
}

func invokeConnectorTool(ctx context.Context, s *Server, c toolCall) (json.RawMessage, error) {
	var a connectorArgs
	if len(c.args) != 0 {
		if err := json.Unmarshal(c.args, &a); err != nil {
			return nil, herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err)
		}
	}
	switch c.name {
	case "connectors_search":
		return marshalConnectorSearch(searchConnectorRecipes(ctx, s, a.Query))
	case "connectors_list":
		items, err := connectorRunList(ctx, s, c)
		return marshalJSON(items, err)
	case "connectors_begin":
		return marshalJSON(beginConnector(ctx, s, c, a.Recipe, a.Target))
	case "connectors_delete":
		return marshalJSON(deleteConnectorRun(ctx, s, c, a.Target))
	default:
		return callProjectedConnector(ctx, s, c)
	}
}

func marshalJSON(v any, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encode connector result: %w", err)
	}
	return raw, nil
}

func marshalConnectorSearch(items []thv1.RecipeCandidate, err error) (json.RawMessage, error) {
	return marshalJSON(map[string]any{"results": items}, err)
}

func searchConnectorRecipes(ctx context.Context, s *Server, query string) ([]thv1.RecipeCandidate, error) {
	query = strings.ToLower(strings.TrimSpace(query))
	out := []thv1.RecipeCandidate{}
	seen := map[string]bool{}
	installed, err := installedRecipes(ctx, s.db)
	if err != nil {
		return nil, err
	}
	for _, recipe := range installed {
		seen[recipeKey(recipe)] = true
		if matchRecipe(recipe, query) {
			out = append(out, thv1.RecipeCandidate{Recipe: recipe, Imported: true, Compatible: localRecipe(recipe), Reason: compatibilityReason(recipe)})
		}
	}
	for _, source := range []string{"mcp", "toolhive"} {
		servers, err := readRegistry(source)
		if err != nil {
			return nil, err
		}
		for _, server := range servers {
			draft, err := draftRecipe(source, server)
			if err != nil || seen[recipeKey(draft)] || !matchRecipe(draft, query) {
				continue
			}
			out = append(out, thv1.RecipeCandidate{Recipe: draft, Compatible: localRecipe(draft), Reason: compatibilityReason(draft)})
		}
	}
	slices.SortFunc(out, func(a, b thv1.RecipeCandidate) int { return strings.Compare(recipeKey(a.Recipe), recipeKey(b.Recipe)) })
	return out, nil
}

func matchRecipe(r thv1.Recipe, query string) bool {
	if _, err := parseRecipeRef(query); err == nil {
		return strings.EqualFold(recipeKey(r), query)
	}
	return strings.Contains(strings.ToLower(r.Registry+" "+r.Name+" "+r.Description), query)
}

func connectorRecipeGuidance(ctx context.Context, s *Server, p thv1.ProjectionResp) error {
	for _, tools := range [][]thv1.ToolInfo{p.Core, p.Extended} {
		i := slices.IndexFunc(tools, func(tool thv1.ToolInfo) bool { return tool.Name == "connectors_begin" })
		if i < 0 {
			continue
		}
		recipes, err := installedRecipes(ctx, s.db)
		if err != nil {
			return err
		}
		var refs []string
		for _, recipe := range recipes {
			if localRecipe(recipe) {
				refs = append(refs, recipeKey(recipe))
			}
		}
		slices.Sort(refs)
		tools[i].CatalogReferences = refs[:min(len(refs), 32)]
	}
	return nil
}

func localRecipe(r thv1.Recipe) bool {
	for _, host := range r.Hosts {
		h := strings.TrimPrefix(strings.ToLower(host), ".")
		if h != "localhost" && h != "127.0.0.1" && h != "::1" {
			return false
		}
	}
	return true
}

func compatibilityReason(r thv1.Recipe) string {
	if localRecipe(r) {
		return ""
	}
	return "remote host deferred to phase 18"
}

type connectorBeginResult struct {
	ID        string `json:"id,omitempty"`
	State     string `json:"state"`
	Inventory string `json:"inventory,omitempty"`
	Request   string `json:"request_id,omitempty"`
	Deadline  int64  `json:"deadline,omitempty"`
}

func beginConnector(ctx context.Context, s *Server, c toolCall, key, targetRaw string) (connectorBeginResult, error) {
	var out connectorBeginResult
	target := normalizeConnectorTarget(targetRaw)
	if target == "" || key == "" {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	recipe, err := loadRecipe(ctx, s.db, key)
	if err != nil {
		return out, err
	}
	if !localRecipe(recipe) {
		return out, herrors.New(herrors.CodeForbidden, "err.tool-denied").With("reason", "remote-target") //nolint:wrapcheck // shared error form
	}
	if err := requireConnectorGrants(s, ctx, c, recipe); err != nil {
		return out, err
	}
	existing, err := connectorSlot(ctx, s.db, c.claims.Owner, c.claims.Space, target)
	if err == nil {
		return resumeConnectorSlot(ctx, s, c, existing, recipe)
	}
	if herrors.CodeOf(err) != herrors.CodeNotFound {
		return out, err
	}
	approval, err := ownerreq.ApproveHumanAction(s.oreq, ctx, c.claims, ownerreq.ActionProposal{
		Group: "connector:" + target + ":", Key: recipe.Digest,
		Prompt: locale.T(locale.FromCode(c.language), "tool.connector-approval", "target", target, "recipe", key),
	})
	if err != nil {
		return out, fmt.Errorf("connector approval: %w", err)
	}
	if approval.State == "pending" {
		return connectorBeginResult{State: "pending", Request: approval.Request, Deadline: approval.Deadline}, nil
	}
	conn, err := createConnector(ctx, s.db, connectorMachine(), connectorCreate{owner: c.claims.Owner, space: c.claims.Space, target: target, key: key, now: s.deps.Now()})
	if err != nil {
		return out, err
	}
	return activateOrFailConnector(ctx, s, c, conn, recipe)
}

func resumeConnectorSlot(ctx context.Context, s *Server, c toolCall, existing connectorRow, recipe thv1.Recipe) (connectorBeginResult, error) {
	var out connectorBeginResult
	if existing.key != recipeKey(recipe) {
		return out, herrors.New(herrors.CodeConflict, "err.machine-state").With("target", existing.target) //nolint:wrapcheck // shared error form
	}
	if existing.state == "live" {
		if err := awaitConnectorCatalog(ctx, s.db, existing.id); err != nil {
			return out, err
		}
		return connectorBeginResult{ID: existing.id, State: "live", Inventory: existing.inventory}, nil
	}
	if existing.state != "pending" {
		return out, herrors.New(herrors.CodeConflict, "err.machine-state").With("state", existing.state) //nolint:wrapcheck // shared error form
	}
	return activateOrFailConnector(ctx, s, c, existing, recipe)
}

func activateOrFailConnector(ctx context.Context, s *Server, c toolCall, conn connectorRow, recipe thv1.Recipe) (connectorBeginResult, error) {
	probe, err := probeConnector(ctx, s, conn, recipe, c.specDigest)
	if err != nil {
		if ferr := failConnector(ctx, s.db, connectorMachine(), conn.id, "probe_failed"); ferr != nil {
			err = errors.Join(err, ferr)
		}
		return connectorBeginResult{}, err
	}
	if err := persistConnectorActivation(ctx, s, probe); err != nil {
		return connectorBeginResult{}, err
	}
	if err := awaitConnectorCatalog(ctx, s.db, conn.id); err != nil {
		return connectorBeginResult{}, err
	}
	return connectorBeginResult{ID: conn.id, State: "live", Inventory: probe.Inventory}, nil
}

func connectorProfile(recipe thv1.Recipe) wv1.Profile {
	return wv1.Profile{Image: recipe.Image, Entrypoint: "/cellinit", Memory: 128 << 20, CPU: 500000000, PIDs: 256,
		OCI: &wv1.OCI{Executor: recipe.Executor, Argv: recipe.Argv, Tools: recipe.Tools,
			Credential: recipe.Credential, Probe: recipe.Executor == "mcp"}}
}

func probeConnector(ctx context.Context, s *Server, conn connectorRow, recipe thv1.Recipe, digest string) (connectorActivation, error) {
	profile := connectorProfile(recipe)
	req := sv1.ClaimWorkerReq{Owner: conn.owner, Space: conn.space, Digest: digest,
		Profile: "connector", Key: "connector-probe-" + conn.id, Launch: &profile, Scope: connectorScopeOf(conn.id)}
	probe := connectorActivation{ID: conn.id,
		Restart: sv1.RestartReq{Space: conn.space, Digest: digest, Key: req.Key, CatalogChanged: true}}
	if conn.inventory != "" {
		req.Key = "connector-inventory-" + rand.Text()
		profile.OCI.Inventory = conn.inventory
		profile.OCI.Probe = false
		recipe.Inventory = conn.inventory
	} else if err := activateConnectorImage(s, ctx, req); err != nil {
		return probe, err
	}
	err := useOCIWorker(ctx, s, req, func(w sv1.ClaimWorkerResp) error {
		probe.Worker = w
		return probe.readInventory(ctx, conn.target, recipe, req.Key)
	})
	return probe, err
}

func requireConnectorGrants(s *Server, ctx context.Context, c toolCall, recipe thv1.Recipe) error {
	spec, digest, err := s.spec(ctx, c.claims.Space)
	if err != nil {
		return err
	}
	if digest != c.specDigest {
		return herrors.ErrStale
	}
	for _, cap := range recipe.Tools {
		if slices.Contains(spec.Grants.Allow, cap) {
			return nil
		}
	}
	return herrors.New(herrors.CodeForbidden, "err.tool-denied")
}

func (a *connectorActivation) readInventory(ctx context.Context, target string, recipe thv1.Recipe, key string) error {
	a.Mapping = map[string]string{}
	for name := range recipe.Tools {
		a.Mapping[connectorProjectionName(target, name)] = name
	}
	if recipe.Executor == "cli" {
		sum := sha256.Sum256([]byte("cli\x00" + recipe.Digest))
		a.Inventory = hex.EncodeToString(sum[:])
		return probeCLIConnector(ctx, a.Worker, key)
	}
	found, err := mcpworker.Probe(ctx, mcpworker.Worker{Slot: a.Worker.SocketSlot, Token: a.Worker.Token, Key: key})
	if err != nil {
		return fmt.Errorf("probe connector worker: %w", err)
	}
	if recipe.Inventory != "" && found.Digest != recipe.Inventory {
		return herrors.New(herrors.CodeConflict, "err.stale")
	}
	a.Inventory, a.Schemas = found.Digest, make(map[string]json.RawMessage)
	for name := range recipe.Tools {
		tool := found.Tools[name]
		if tool == nil {
			return fmt.Errorf("declared connector tool %s missing", name)
		}
		params, err := json.Marshal(tool.InputSchema)
		if err != nil {
			return fmt.Errorf("encode connector input schema: %w", err)
		}
		a.Schemas[name] = params
	}
	return nil
}

func probeCLIConnector(ctx context.Context, w sv1.ClaimWorkerResp, key string) error {
	raw, err := callCLI(ctx, w, key, json.RawMessage(`{}`))
	if err != nil {
		return err
	}
	var result wv1.ExecResp
	if err := json.Unmarshal(raw, &result); err != nil {
		return fmt.Errorf("decode CLI connector probe: %w", err)
	}
	if result.Status != "exited" || result.ExitCode != 0 || result.TimedOut {
		return fmt.Errorf("CLI connector probe did not exit successfully")
	}
	return nil
}

type connectorActivation struct {
	ID, Inventory string
	Mapping       map[string]string
	Schemas       map[string]json.RawMessage
	Worker        sv1.ClaimWorkerResp
	Restart       sv1.RestartReq
}

func persistConnectorActivation(ctx context.Context, s *Server, a connectorActivation) error {
	mapping, err := json.Marshal(a.Mapping)
	if err != nil {
		return fmt.Errorf("encode connector tool map: %w", err)
	}
	schemas, err := json.Marshal(a.Schemas)
	if err != nil {
		return fmt.Errorf("encode connector schemas: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("connector activation begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	if _, err := tx.ExecContext(ctx, `UPDATE connectors SET inventory=$2,inventory_tools=$3,inventory_schemas=$4 WHERE id=$1`,
		a.ID, a.Inventory, mapping, schemas); err != nil {
		return fmt.Errorf("connector inventory write: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO connector_resources(connector,kind,ref,generation,lease)
		VALUES($1,'worker',$2,$3,$4) ON CONFLICT(connector,kind,ref) DO UPDATE SET generation=excluded.generation,lease=excluded.lease,cleared_at=NULL`,
		a.ID, a.Worker.Worker, a.Worker.Generation, a.Worker.Lease); err != nil {
		return fmt.Errorf("connector resource write: %w", err)
	}
	payload, err := json.Marshal(a.Restart)
	if err != nil {
		return fmt.Errorf("encode connector catalog reload: %w", err)
	}
	effects := []fsm.Effect{{Topic: connectorCatalogTopic, Payload: payload}}
	if err := connectorMachine().Transition(ctx, tx, fsm.Request{ID: a.ID, Event: "activate", Actor: "probe", Effects: effects}, nil); err != nil {
		return fmt.Errorf("connector activation transition: %w", err)
	}
	if err := connectorJournalTx(ctx, tx, a.ID, "probe_passed_activated"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("connector activation commit: %w", err)
	}
	return nil
}

type connectorListItem struct {
	ID        string `json:"id"`
	Target    string `json:"target"`
	Recipe    string `json:"recipe"`
	State     string `json:"state"`
	Inventory string `json:"inventory,omitempty"`
	Receipt   bool   `json:"receipt,omitempty"`
	Request   string `json:"request_id,omitempty"`
	Deadline  int64  `json:"deadline,omitempty"`
}

func connectorRunList(ctx context.Context, s *Server, c toolCall) ([]connectorListItem, error) {
	rows, err := s.db.QueryContext(ctx, connectorSelect+` WHERE c.owner=$1 AND c.space=$2 ORDER BY c.target,c.created_at`, c.claims.Owner, c.claims.Space)
	if err != nil {
		return nil, fmt.Errorf("list connectors: %w", err)
	}
	defer rows.Close() //nolint:errcheck // best-effort close
	out := []connectorListItem{}
	for rows.Next() {
		conn, err := scanConnector(rows)
		if err != nil {
			return nil, err
		}
		item := connectorListItem{ID: conn.id, Target: conn.target, Recipe: conn.key, State: conn.state, Inventory: conn.inventory}
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM connector_zero_receipts WHERE connector=$1)`, conn.id).Scan(&item.Receipt); err != nil {
			return nil, fmt.Errorf("connector receipt read: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("connector rows: %w", err)
	}
	return out, nil
}

func deleteConnectorRun(ctx context.Context, s *Server, c toolCall, targetRaw string) (connectorListItem, error) {
	target := normalizeConnectorTarget(targetRaw)
	if target == "" {
		return connectorListItem{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	conn, err := connectorByTarget(ctx, s.db, c.claims.Owner, c.claims.Space, target)
	if err != nil {
		return connectorListItem{}, err
	}
	if conn.state == "deleting" {
		return connectorListItem{ID: conn.id, Target: conn.target, Recipe: conn.key, State: conn.state, Inventory: conn.inventory}, nil
	}
	if conn.state != "live" {
		return connectorListItem{}, herrors.New(herrors.CodeConflict, "err.machine-state").With("state", conn.state) //nolint:wrapcheck // shared error form
	}
	action := "connector-delete:" + target + ":" + conn.key
	approval, err := ownerreq.ApproveHumanAction(s.oreq, ctx, c.claims, ownerreq.ActionProposal{
		Key: action, Prompt: "Delete connector target " + target + " and remove its local resources?",
	})
	if err != nil {
		return connectorListItem{}, fmt.Errorf("connector delete approval: %w", err)
	}
	if approval.State == "pending" {
		return connectorListItem{ID: conn.id, Target: conn.target, Recipe: conn.key, State: "pending", Inventory: conn.inventory,
			Request: approval.Request, Deadline: approval.Deadline}, nil
	}
	if err := queueConnectorDelete(ctx, s, conn.id); err != nil {
		return connectorListItem{}, err
	}
	conn.state = "deleting"
	return connectorListItem{ID: conn.id, Target: conn.target, Recipe: conn.key, State: conn.state, Inventory: conn.inventory}, nil
}

func callProjectedConnector(ctx context.Context, s *Server, c toolCall) (json.RawMessage, error) {
	if c.key == "" || len(c.key) > 256 {
		return nil, herrors.New(herrors.CodeInvalid, "err.missing-input")
	}
	def := projectedConnectorDef(c)
	if def.Target == "" || def.Actual == "" {
		return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	conn, err := connectorByTarget(ctx, s.db, c.claims.Owner, c.claims.Space, def.Target)
	if err != nil || conn.state != "live" {
		return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	recipe, err := loadRecipe(ctx, s.db, conn.key)
	if err != nil {
		return nil, err
	}
	profile := connectorProfile(recipe)
	if profile.OCI.Probe {
		profile.OCI.Inventory = conn.inventory
		profile.OCI.Probe = false
	}
	sum := sha256.Sum256([]byte(c.claims.Run + "\x00" + c.key))
	key := "connector-call-" + hex.EncodeToString(sum[:])
	req := sv1.ClaimWorkerReq{Owner: c.claims.Owner, Space: c.claims.Space, Digest: c.specDigest,
		Profile: "connector", Key: key, Launch: &profile, Scope: connectorScopeOf(conn.id)}
	receipt := terminalCall{id: key, digest: fmt.Sprintf("%x", sha256.Sum256(
		[]byte(conn.id+"\x00"+c.name+"\x00"+c.specDigest+"\x00"+string(c.args))))}
	return useOCIOnce(ctx, s, req, receipt, func(w sv1.ClaimWorkerResp) (json.RawMessage, error) {
		latest, err := connectorByID(ctx, s.db, conn.id)
		if err != nil {
			return nil, err
		}
		if latest.state != "live" {
			return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
		}
		return invokeConnectorWorker(ctx, connectorWorkerCall{recipe: recipe, actual: def.Actual, worker: w, key: key, inventory: conn.inventory, args: c.args})
	})
}

func projectedConnectorDef(c toolCall) toolDef {
	for _, item := range c.ts.Tools {
		if item.Name == c.name {
			return item
		}
	}
	return toolDef{}
}

type connectorWorkerCall struct {
	recipe         thv1.Recipe
	actual         string
	worker         sv1.ClaimWorkerResp
	key, inventory string
	args           json.RawMessage
}

func invokeConnectorWorker(ctx context.Context, in connectorWorkerCall) (json.RawMessage, error) {
	if in.recipe.Executor == "cli" {
		return callCLI(ctx, in.worker, in.key, in.args)
	}
	result, err := mcpworker.Call(ctx, mcpworker.Worker{Slot: in.worker.SocketSlot, Token: in.worker.Token, Key: in.key}, in.inventory,
		&mcp.CallToolParams{Name: in.actual, Arguments: in.args})
	if err != nil {
		return nil, fmt.Errorf("call connector MCP worker: %w", err)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("encode connector MCP result: %w", err)
	}
	return raw, nil
}
