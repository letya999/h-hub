package svc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	regwire "github.com/letya999/h-hub/contracts/toolhub/registry"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	mcpv1 "github.com/letya999/h-hub/contracts/worker/mcp"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/log"
	"github.com/letya999/h-hub/shared/store"
)

func invokeConnectorTool(ctx context.Context, s *Server, c toolCall) (json.RawMessage, error) {
	var a struct {
		thv1.ConnectorArgs
		removalArgs
		History bool `json:"include_history"`
	}
	if len(c.args) != 0 {
		if err := json.Unmarshal(c.args, &a); err != nil {
			return nil, herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err)
		}
	}
	switch c.name {
	case "connectors_search":
		return marshalJSON(searchConnectorRecipes(ctx, s, a.Query))
	case "search_web":
		client, err := connectorEgress(ctx, s)
		if err != nil {
			return nil, err
		}
		return marshalJSON(client.WebSearch(ctx, ev1.WebSearchReq{Query: a.Query}, c.key))
	case "connectors_list":
		items, err := connectorList(ctx, s, c.claims.Owner, c.claims.Space, a.History)
		return marshalJSON(items, err)
	case "connectors_begin":
		return marshalJSON(beginConnector(ctx, s, c, a.ConnectorArgs))
	case "connectors_delete":
		a.target = a.Target
		return marshalJSON(proposeConnectorRemoval(ctx, s, c, a.removalArgs))
	case "connectors_edit":
		return marshalJSON(proposeConnectorEdit(ctx, s, c, a.ConnectorArgs))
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
		return nil, fmt.Errorf("encode tool result: %w", err)
	}
	return raw, nil
}

type recipeResult struct {
	Recipe     thv1.Recipe `json:"recipe"`
	Imported   bool        `json:"imported"`
	Compatible bool        `json:"compatible"`
	Reason     string      `json:"reason,omitempty"`
	State      string      `json:"state"`
}

func searchConnectorRecipes(ctx context.Context, s *Server, query string) (map[string]any, error) {
	query = strings.TrimSpace(query)
	out := []recipeResult{}
	for _, state := range []string{recipePublished, recipeDraft} {
		recipes, err := catalogRecipes(ctx, s.db, state)
		if err != nil {
			return nil, err
		}
		slices.SortFunc(recipes, func(a, b thv1.Recipe) int { return strings.Compare(a.Ref(), b.Ref()) })
		for _, recipe := range recipes {
			if regwire.Matches(recipe, strings.ToLower(query)) {
				reason := recipe.CompatibilityReason()
				out = append(out, recipeResult{Recipe: recipe, Imported: true, Compatible: reason == "", Reason: reason, State: state})
			}
		}
	}
	result := map[string]any{"results": out}
	if ev1.ValidCatalogQuery(query) {
		if client, err := connectorEgress(ctx, s); err == nil {
			result["catalog"] = thv1.SearchCatalog(ctx, client, query)
		}
	}
	return result, nil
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
		refs := regwire.LaunchableRefs(recipes)
		tools[i].CatalogReferences = refs[:min(len(refs), 32)]
	}
	return nil
}

func beginConnector(ctx context.Context, s *Server, c toolCall, a thv1.ConnectorArgs) (thv1.BeginConnectorResult, error) {
	ctx = log.Correlate(ctx, c.claims.Run)
	if s.l != nil {
		s.l.Info(ctx, "connector source requested")
	}
	key, target := a.Recipe, thv1.ConnectorTarget(a.Target)
	repository, _ := thv1.GitSourceLink(key)
	if target == "" || key == "" || !a.ValidSourceOptions(repository != "") {
		return thv1.BeginConnectorResult{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if repository != "" || thv1.ExternalRecipeSource(key) {
		return beginExternalConnector(ctx, s, c, a, target)
	}
	return beginStoredRecipe(ctx, s, c, a, target)
}

func beginStoredRecipe(ctx context.Context, s *Server, c toolCall, a thv1.ConnectorArgs, target string) (thv1.BeginConnectorResult, error) {
	revisionRow, err := recipeRevisionByRef(ctx, s.db, a.Recipe)
	if err != nil {
		return thv1.BeginConnectorResult{}, err
	}
	if revisionRow.state != recipePublished && revisionRow.state != recipeDraft {
		return thv1.BeginConnectorResult{}, herrors.ErrStale
	}
	review := reviewForRevision(thv1.ConnectorReview{Target: target, Passport: c.specDigest}, revisionRow)
	if a.Action == "retire" {
		if !review.Installed {
			return thv1.BeginConnectorResult{}, herrors.ErrStale
		}
		review.Retire = true
		if _, err := reviewRights(ctx, s, c.claims.Owner, c.claims.Space, &review); err != nil {
			return thv1.BeginConnectorResult{}, err
		}
		return requestExternalReview(ctx, s, c, review)
	}
	return beginRecipeInventory(ctx, s, c, review, a.Action)
}

func beginRecipeInventory(ctx context.Context, s *Server, c toolCall, review thv1.ConnectorReview, action string) (thv1.BeginConnectorResult, error) {
	if action == "" {
		return beginReviewedConnector(ctx, s, c, review)
	}
	if !review.Installed {
		return thv1.BeginConnectorResult{}, herrors.ErrStale
	}
	review, err := review.ReviewInventory(action, c.claims.Run, c.key)
	if err != nil {
		return thv1.BeginConnectorResult{}, fmt.Errorf("prepare connector inventory review: %w", err)
	}
	return beginRecipeDraft(ctx, s, c, review, false)
}

func probeConnector(ctx context.Context, s *Server, conn connectorRow, recipe thv1.Recipe, digest string) (_ connectorActivation, err error) {
	if recipe.Executor() == "command" {
		return connectorActivation{ID: conn.id, Inventory: recipe.Digest,
			Mapping: recipe.ToolMapping(conn.target), Schemas: thv1.CommandSchemas(recipe),
			Restart: sv1.RestartReq{Space: conn.space, Digest: digest, Key: conn.probeKey(), CatalogChanged: true}}, nil
	}
	if recipe.Executor() == "remote-mcp" {
		return probeRemoteConnector(ctx, s, conn, recipe, digest)
	}
	profile := recipe.WorkerProfile()
	release, err := leaseConnectorProxy(ctx, s, recipe, &profile, conn.probeKey())
	if err != nil {
		return connectorActivation{}, err
	}
	defer func() { err = errors.Join(err, release()) }()
	req := sv1.ClaimWorkerReq{Owner: conn.owner, Space: conn.space, Digest: digest,
		Profile: "connector", Key: conn.probeKey(), Launch: &profile, Scope: connectorScopeOf(conn.id)}
	probe := connectorActivation{ID: conn.id,
		Restart: sv1.RestartReq{Space: conn.space, Digest: digest, Key: req.Key, CatalogChanged: true}}
	if conn.inventory != "" {
		req.Key = "connector-inventory-" + rand.Text()
		profile.OCI.Inventory = conn.inventory
		profile.OCI.Probe = false
		recipe.Inventory.Digest = conn.inventory
	} else if err := activateConnectorImage(s, ctx, req); err != nil {
		return probe, err
	}
	err = useOCIWorker(ctx, s, req, time.Minute, func(w sv1.ClaimWorkerResp) error {
		probe.Worker = w
		in := connectorWorkerCall{worker: w, key: req.Key, recipe: recipe}
		if recipe.Launch.CLI != nil {
			return probe.readInventory(ctx, conn.target, recipe, req.Key, "")
		}
		_, err := useConnectorPeer(ctx, s, conn, in, func(envelope string) (json.RawMessage, error) {
			return nil, probe.readInventory(ctx, conn.target, recipe, req.Key, envelope)
		})
		return err
	})
	return probe, err
}

func (a *connectorActivation) readInventory(ctx context.Context, target string, recipe thv1.Recipe, key, envelope string) error {
	a.Mapping = recipe.ToolMapping(target)
	probe, err := thv1.ProbeWorkerRecipe(ctx, recipe, mcpv1.Worker{Slot: a.Worker.SocketSlot, Token: a.Worker.Token, Key: key, Envelope: envelope})
	a.Inventory, a.Schemas, a.Descriptions, a.ReadOnly = probe.Digest, probe.Schemas, probe.Descriptions, probe.ReadOnly
	return err //nolint:wrapcheck // the worker probe labels failures
}

type connectorActivation struct {
	ID, Inventory string
	Request       string
	Mapping       map[string]string
	Schemas       map[string]json.RawMessage
	Descriptions  map[string]string
	ReadOnly      []string
	Worker        sv1.ClaimWorkerResp
	Restart       sv1.RestartReq
	RecipeKey     string
	Publication   *recipePublication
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
	payload, err := json.Marshal(a.Restart)
	if err != nil {
		return fmt.Errorf("encode connector catalog reload: %w", err)
	}
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // preserve typed connector refusals
		if err := a.admitRecipe(ctx, tx); err != nil {
			return err
		}
		effects := []fsm.Effect{{Topic: connectorCatalogTopic, Payload: payload}}
		if err := connectorMachine().Transition(ctx, tx, fsm.Request{ID: a.ID, Event: "activate", Actor: "probe", Effects: effects}, nil); err != nil {
			return fmt.Errorf("connector activation transition: %w", err)
		}
		res, err := tx.ExecContext(ctx, `UPDATE connectors SET inventory=$2,inventory_tools=$3,inventory_schemas=$4
			WHERE id=$1 AND ($5='' OR request_id=$5)`, a.ID, a.Inventory, mapping, schemas, a.Request)
		if err != nil {
			return fmt.Errorf("connector inventory write: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return herrors.ErrStale
		}
		return connectorJournalTx(ctx, tx, a.ID, "probe_passed_activated")
	})
}

func (a connectorActivation) admitRecipe(ctx context.Context, tx *sql.Tx) error {
	if a.Publication != nil {
		return publishRecipe(ctx, tx, *a.Publication)
	}
	if a.RecipeKey != "" {
		return requirePublishedRecipe(ctx, tx, a.RecipeKey)
	}
	return nil
}

func callProjectedConnector(ctx context.Context, s *Server, c toolCall) (json.RawMessage, error) {
	conn, actual, err := activeProjectedConnector(ctx, s, c)
	if err != nil {
		return nil, err
	}
	raw, err := dispatchProjectedConnector(ctx, s, c, conn, actual)
	if mcpv1.IsInventoryChange(err) {
		return nil, errors.Join(err, retireConnectorInventory(ctx, s, conn, c.specDigest))
	}
	return raw, err
}

func projectedConnectorReplay(ctx context.Context, s *Server, c toolCall) (thv1.InvokeResp, bool, error) {
	if !strings.HasPrefix(c.name, "conn_") {
		return thv1.InvokeResp{}, false, nil
	}
	conn, _, err := activeProjectedConnector(ctx, s, c)
	if err != nil {
		return thv1.InvokeResp{}, false, err
	}
	raw, found, err := terminalResult(s.db, ctx, projectedConnectorReceipt(c, conn.id))
	if !found || err != nil {
		return thv1.InvokeResp{}, found, err
	}
	replay, err := completeToolResult(ctx, s, c, raw, true)
	return replay, true, err
}

func activeProjectedConnector(ctx context.Context, s *Server, c toolCall) (connectorRow, string, error) {
	if c.key == "" || len(c.key) > 256 {
		return connectorRow{}, "", herrors.New(herrors.CodeInvalid, "err.missing-input")
	}
	def := projectedConnectorDef(c)
	if def.Target == "" || def.Actual == "" {
		return connectorRow{}, "", herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	conn, err := connectorSlot(ctx, s.db, c.claims.Owner, c.claims.Space, def.Target)
	if err != nil || conn.state != "live" || conn.id != def.ConnectorID {
		return connectorRow{}, "", herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return conn, def.Actual, nil
}

func projectedConnectorReceipt(c toolCall, id string) terminalCall {
	sum := sha256.Sum256([]byte(c.claims.Run + "\x00" + c.key))
	return terminalCall{id: "connector-call-" + hex.EncodeToString(sum[:]), digest: fmt.Sprintf("%x", sha256.Sum256(
		[]byte(id+"\x00"+c.name+"\x00"+c.specDigest+"\x00"+string(c.args))))}
}

func dispatchProjectedConnector(ctx context.Context, s *Server, c toolCall, conn connectorRow, actual string) (_ json.RawMessage, err error) {
	recipe, err := liveConnectorRecipe(ctx, s.db, conn)
	if err != nil {
		return nil, err
	}
	if !recipe.Compatible() {
		return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	receipt := projectedConnectorReceipt(c, conn.id)
	key := receipt.id
	if recipe.Executor() == "remote-mcp" || recipe.Executor() == "command" {
		return callEgressConnector(ctx, s, receipt, egressCall{Recipe: recipe, Connector: conn, Tool: actual, Args: c.args})
	}
	profile := recipe.WorkerProfile()
	if profile.OCI.Probe {
		profile.OCI.Inventory = conn.inventory
		profile.OCI.Probe = false
	}
	release, err := leaseConnectorProxy(ctx, s, recipe, &profile, key)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, release()) }()
	req := sv1.ClaimWorkerReq{Owner: c.claims.Owner, Space: c.claims.Space, Digest: c.specDigest,
		Profile: "connector", Key: key, Launch: &profile, Scope: connectorScopeOf(conn.id)}
	return useOCIOnce(ctx, s, req, receipt, func(w sv1.ClaimWorkerResp) (json.RawMessage, error) {
		in := connectorWorkerCall{recipe: recipe, actual: actual, worker: w, key: key, inventory: conn.inventory, args: c.args}
		return callLiveConnectorWorker(ctx, s, conn, in)
	})
}

func callLiveConnectorWorker(ctx context.Context, s *Server, conn connectorRow, in connectorWorkerCall) (json.RawMessage, error) {
	if err := requireLiveConnector(ctx, s, conn.id); err != nil {
		return nil, err
	}
	return useConnectorPeer(ctx, s, conn, in, func(envelope string) (json.RawMessage, error) {
		worker := mcpv1.Worker{Slot: in.worker.SocketSlot, Token: in.worker.Token, Key: in.key, Envelope: envelope}
		return thv1.CallWorkerRecipe(ctx, worker, thv1.WorkerToolCall{Recipe: in.recipe, Actual: in.actual, Inventory: in.inventory, Arguments: in.args})
	})
}

func requireLiveConnector(ctx context.Context, s *Server, id string) error {
	latest, err := connectorByID(ctx, s.db, id)
	if err == nil && latest.state != "live" {
		return herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return err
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

// leaseConnectorProxy registers the approved destinations for one worker operation.
func leaseConnectorProxy(ctx context.Context, s *Server, recipe thv1.Recipe, profile *wv1.Profile, key string) (func() error, error) {
	if len(recipe.Network.Hosts) == 0 {
		return func() error { return nil }, nil
	}
	spec := connectorProxyLease(ctx, recipe, key+"/"+rand.Text(), s.deps.Now())
	token, err := ev1.MintProxyLease(s.deps.SelfKey, spec)
	if err != nil {
		return nil, fmt.Errorf("connector egress lease: %w", err)
	}
	client, err := connectorEgress(ctx, s)
	if err != nil {
		return nil, err
	}
	if err := client.ControlProxyLease(ctx, ev1.ProxyLeaseControl{Token: token, Action: ev1.OpenProxyLeaseAction}); err != nil {
		return nil, fmt.Errorf("register connector egress lease: %w", err)
	}
	profile.OCI.ProxyLease = token
	return func() error {
		const closeTimeout = 3 * time.Second
		settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
		defer cancel()
		if err := client.ControlProxyLease(settle, ev1.ProxyLeaseControl{Token: token, Action: ev1.CloseProxyLease}); err != nil {
			return fmt.Errorf("close connector egress lease: %w", err)
		}
		return nil
	}, nil
}

func connectorProxyLease(ctx context.Context, recipe thv1.Recipe, call string, now time.Time) ev1.ProxyLease {
	until := now.Add(ev1.ProxyLeaseLifetime)
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(until) {
		until = deadline
	}
	return ev1.ProxyLease{Recipe: recipe.ContentDigest(), Call: call, Hosts: recipe.Network.Hosts,
		Expires: until.Unix(), PublicOnly: thv1.OriginBound(recipe)}
}
