package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	regwire "github.com/letya999/h-hub/contracts/toolhub/registry"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/store"
)

const connectorDeleteAction = "delete-connector/"

func connectorRights(ctx context.Context, s *Server, owner, space, passport string) (specView, error) {
	spec, current, err := s.spec(ctx, space)
	if err == nil && (passport != current || spec.owner != owner || !slices.Contains(spec.Tools.Names(), "connectors") || spec.Tools.Executor("connectors") != "toolhub" ||
		!slices.Contains(spec.Grants.Allow, "connectors.manage")) {
		err = herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return spec, err
}

func applyConnectorDelete(ctx context.Context, s *Server, a ownerreq.ApprovedAction, approved string) (string, error) {
	id, digest, _ := strings.Cut(approved, "/")
	_, err := connectorRights(ctx, s, a.Owner, a.Space, digest)
	if herrors.CodeOf(err) == herrors.CodeForbidden {
		return "channel.connector-refused", nil
	}
	if err != nil {
		return "", err
	}
	c, err := connectorByID(ctx, s.db, id)
	if err != nil {
		return "", err
	}
	if c.owner != a.Owner || c.space != a.Space {
		return "channel.connector-refused", nil
	}
	switch c.state {
	case "deleting", "gone":
		return "channel.connector-deleting", nil
	case "live", "pending", "review-stale":
		return "channel.connector-deleting", queueConnectorDelete(ctx, s, c, digest)
	default:
		return "channel.connector-refused", nil
	}
}

func connectorHandlers(s *Server) thv1.ConnectorHandlers {
	return thv1.ConnectorHandlers{
		RecipeImport: func(ctx context.Context, r thv1.RecipeImportReq) (thv1.RecipeImportResp, error) {
			return recipeImport(ctx, s, r)
		},
		RecipeExport: func(ctx context.Context, r thv1.RecipeExportReq) (thv1.RecipeArtifact, error) {
			return recipeExport(ctx, s, r)
		},
		ListConnectors: func(ctx context.Context, r thv1.ListConnectorsReq) (thv1.ListConnectorsResp, error) {
			return listConnectors(ctx, s, r)
		},
		DeleteConnector: func(ctx context.Context, r thv1.DeleteConnectorReq) (thv1.DeleteConnectorResp, error) {
			return deleteConnector(ctx, s, r)
		},
	}
}

func recipeImport(ctx context.Context, s *Server, r thv1.RecipeImportReq) (thv1.RecipeImportResp, error) {
	var out thv1.RecipeImportResp
	if !auth.CanAct(httpapi.CallerScope(ctx), auth.Scope{Purpose: "operator", Subject: "operator"}) {
		return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if r.Artifact != nil {
		recipe, err := r.ArtifactRecipe()
		if err != nil {
			return out, fmt.Errorf("validate imported recipe: %w", err)
		}
		return importRecipeDraft(ctx, s, recipe, true)
	}
	ref, err := thv1.ParseRecipeRef(r.Ref)
	if err != nil {
		return out, fmt.Errorf("read import reference: %w", err)
	}
	if ref.Registry == "package" && r.PackageOnly() {
		return importPackageRecipe(ctx, s, ref, *r.Package)
	}
	recipe, err := regwire.DraftImport(ref, r)
	if err != nil {
		return out, fmt.Errorf("draft imported recipe: %w", err)
	}
	return importRecipeDraft(ctx, s, recipe, false)
}

func importRecipeDraft(ctx context.Context, s *Server, recipe thv1.Recipe, revision bool) (thv1.RecipeImportResp, error) {
	r, err := store.Transaction(ctx, s.db, func(tx *sql.Tx) (recipeRevision, error) {
		return recordRecipeDraft(ctx, tx, recipeDraftInput{recipe: recipe, now: s.deps.Now(), revision: revision})
	})
	if err != nil {
		return thv1.RecipeImportResp{}, err //nolint:wrapcheck // preserve import refusal
	}
	return thv1.RecipeImportResp{Recipe: r.recipe}, nil
}

func recipeExport(ctx context.Context, s *Server, r thv1.RecipeExportReq) (thv1.RecipeArtifact, error) {
	if !auth.CanAct(httpapi.CallerScope(ctx), auth.Scope{Purpose: "operator", Subject: "operator"}) {
		return thv1.RecipeArtifact{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	recipe, err := loadRecipe(ctx, s.db, r.Ref)
	if err != nil {
		return thv1.RecipeArtifact{}, err
	}
	recipe.Digest = recipe.ContentDigest()
	artifact := thv1.RecipeArtifact{Recipe: recipe}
	if err := artifact.Validate(); err != nil {
		return thv1.RecipeArtifact{}, fmt.Errorf("validate recipe export: %w", err)
	}
	return artifact, nil
}

func connectorInfo(c connectorRow, receipt bool) thv1.ConnectorInfo {
	return thv1.ConnectorInfo{ID: c.id, Target: c.target, Recipe: c.key, State: c.state, Inventory: c.inventory, Receipt: receipt}
}

func listConnectors(ctx context.Context, s *Server, req thv1.ListConnectorsReq) (thv1.ListConnectorsResp, error) {
	var out thv1.ListConnectorsResp
	scope, err := idv1.ScopeFrom(ctx)
	if err != nil {
		return out, fmt.Errorf("connector owner scope: %w", err)
	}
	out.Connectors, err = connectorList(ctx, s, scope.Owner, scope.Space, req.IncludeHistory)
	return out, err
}

func connectorList(ctx context.Context, s *Server, owner, space string, includeHistory bool) ([]thv1.ConnectorInfo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.id,c.target,c.recipe_key,m.state,c.inventory,z.connector IS NOT NULL,
		COALESCE((SELECT am.state FROM connector_attempts a JOIN fsm.machines am ON am.kind='connector-attempt'
			AND am.id=a.id::text WHERE a.connector=c.id ORDER BY a.id DESC LIMIT 1),'')
		FROM connectors c JOIN fsm.machines m ON m.kind='connector' AND m.id=c.id
		LEFT JOIN connector_zero_receipts z ON z.connector=c.id
		WHERE c.owner=$1 AND c.space=$2 AND ($3 OR EXISTS (
			SELECT 1 FROM connector_slots slot WHERE slot.owner=c.owner AND slot.space=c.space
			AND slot.target=c.target AND slot.connector=c.id))
		ORDER BY c.target,c.created_at`, owner, space, includeHistory)
	if err != nil {
		return nil, fmt.Errorf("list connectors: %w", err)
	}
	return store.CollectRows(rows, []thv1.ConnectorInfo{}, func(row store.RowScanner) (thv1.ConnectorInfo, error) { //nolint:wrapcheck // CollectRows supplies database context.
		var item thv1.ConnectorInfo
		err := row.Scan(&item.ID, &item.Target, &item.Recipe, &item.State, &item.Inventory, &item.Receipt, &item.Attempt)
		return item, err //nolint:wrapcheck // CollectRows wraps the scan error.
	})
}

func deleteConnector(ctx context.Context, s *Server, r thv1.DeleteConnectorReq) (thv1.DeleteConnectorResp, error) {
	var out thv1.DeleteConnectorResp
	scope, err := idv1.ScopeFrom(ctx)
	if err != nil {
		return out, fmt.Errorf("connector owner scope: %w", err)
	}
	target := thv1.ConnectorTarget(r.Target)
	if target == "" {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("field", "target") //nolint:wrapcheck // shared error form
	}
	c, err := connectorSlot(ctx, s.db, scope.Owner, scope.Space, target)
	if err != nil {
		return out, err
	}
	if !auth.CanAct(auth.Scope{Owner: scope.Owner, Space: scope.Space}, auth.Scope{Owner: c.owner, Space: c.space}) {
		return out, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if c.state == "deleting" {
		return thv1.DeleteConnectorResp{Connector: connectorInfo(c, false)}, nil
	}
	if !slices.Contains([]string{"live", "pending", "review-stale"}, c.state) {
		return out, herrors.New(herrors.CodeConflict, "err.machine-state").With("state", c.state) //nolint:wrapcheck // shared error form
	}
	_, digest, err := s.spec(ctx, c.space)
	if err != nil {
		return out, err
	}
	if err := queueConnectorDelete(ctx, s, c, digest); err != nil {
		return out, err
	}
	c, err = connectorByID(ctx, s.db, c.id)
	if err != nil {
		return out, err
	}
	return thv1.DeleteConnectorResp{Connector: connectorInfo(c, false)}, nil
}

func queueConnectorDelete(ctx context.Context, s *Server, conn connectorRow, digest string) error {
	id := conn.id
	payload, err := json.Marshal(sv1.RestartReq{Space: conn.space, Digest: digest, Key: "connector-delete-" + id, CatalogChanged: true})
	if err != nil {
		return fmt.Errorf("encode connector removal projection: %w", err)
	}
	effects := []fsm.Effect{{Topic: connectorCatalogTopic, Payload: payload}, {Topic: "connector-finalize", Payload: []byte(id)}}
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // preserve typed connector refusals
		if err := connectorJournalTx(ctx, tx, id, "admission_revoked_projection_removed"); err != nil {
			return err
		}
		if err := connectorMachine().Transition(ctx, tx, fsm.Request{ID: id, Event: "delete", Actor: "owner", Effects: effects}, nil); err != nil {
			return fmt.Errorf("connector delete transition: %w", err)
		}
		return nil
	})
}

func connectorScopeOf(id string) string { return "connector/" + id }
