package svc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/httpapi"
)

func connectorHandlers(s *Server) thv1.ConnectorHandlers {
	return thv1.ConnectorHandlers{
		RecipeImport: func(ctx context.Context, r thv1.RecipeImportReq) (thv1.RecipeImportResp, error) {
			return recipeImport(ctx, s, r)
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
	ref, err := parseRecipeRef(r.Ref)
	if err != nil {
		return out, err
	}
	if ref.registry != "mcp" && ref.registry != "toolhive" {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("field", "registry") //nolint:wrapcheck // shared error form
	}
	record, err := registryRecord(ref.registry, ref.name, ref.version)
	if err != nil {
		return out, err
	}
	recipe, err := draftRecipe(ref.registry, record)
	if err != nil {
		return out, err
	}
	if err := putRecipe(ctx, s.db, recipe); err != nil {
		return out, err
	}
	return thv1.RecipeImportResp{Recipe: recipe}, nil
}

func connectorInfo(c connectorRow, receipt bool) thv1.ConnectorInfo {
	return thv1.ConnectorInfo{ID: c.id, Target: c.target, Recipe: c.key, State: c.state, Inventory: c.inventory, Receipt: receipt}
}

func listConnectors(ctx context.Context, s *Server, _ thv1.ListConnectorsReq) (thv1.ListConnectorsResp, error) {
	var out thv1.ListConnectorsResp
	scope, err := idv1.ScopeFrom(ctx)
	if err != nil {
		return out, fmt.Errorf("connector owner scope: %w", err)
	}
	rows, err := s.db.QueryContext(ctx, connectorSelect+` WHERE c.owner=$1 AND c.space=$2 ORDER BY c.target,c.created_at`, scope.Owner, scope.Space)
	if err != nil {
		return out, fmt.Errorf("list connectors: %w", err)
	}
	defer rows.Close() //nolint:errcheck // best-effort close
	for rows.Next() {
		c, err := scanConnector(rows)
		if err != nil {
			return out, err
		}
		var receipt bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM connector_zero_receipts WHERE connector=$1)`, c.id).Scan(&receipt); err != nil {
			return out, fmt.Errorf("connector receipt read: %w", err)
		}
		out.Connectors = append(out.Connectors, connectorInfo(c, receipt))
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("connector rows: %w", err)
	}
	return out, nil
}

func deleteConnector(ctx context.Context, s *Server, r thv1.DeleteConnectorReq) (thv1.DeleteConnectorResp, error) {
	var out thv1.DeleteConnectorResp
	scope, err := idv1.ScopeFrom(ctx)
	if err != nil {
		return out, fmt.Errorf("connector owner scope: %w", err)
	}
	target := normalizeConnectorTarget(r.Target)
	if target == "" {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("field", "target") //nolint:wrapcheck // shared error form
	}
	c, err := connectorByTarget(ctx, s.db, scope.Owner, scope.Space, target)
	if err != nil {
		return out, err
	}
	if !auth.CanAct(auth.Scope{Owner: scope.Owner, Space: scope.Space}, auth.Scope{Owner: c.owner, Space: c.space}) {
		return out, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if c.state == "gone" {
		var receipt bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM connector_zero_receipts WHERE connector=$1)`, c.id).Scan(&receipt); err != nil {
			return out, fmt.Errorf("connector receipt read: %w", err)
		}
		return thv1.DeleteConnectorResp{Connector: connectorInfo(c, receipt)}, nil
	}
	if c.state != "live" {
		return out, herrors.New(herrors.CodeConflict, "err.machine-state").With("state", c.state) //nolint:wrapcheck // shared error form
	}
	if err := queueConnectorDelete(ctx, s, c.id); err != nil {
		return out, err
	}
	c, err = connectorByID(ctx, s.db, c.id)
	if err != nil {
		return out, err
	}
	return thv1.DeleteConnectorResp{Connector: connectorInfo(c, false)}, nil
}

func queueConnectorDelete(ctx context.Context, s *Server, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("connector delete begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	if _, err := tx.ExecContext(ctx, `DELETE FROM connector_slots WHERE connector=$1`, id); err != nil {
		return fmt.Errorf("revoke connector projection: %w", err)
	}
	if err := connectorJournalTx(ctx, tx, id, "admission_revoked_projection_removed"); err != nil {
		return err
	}
	effects := []fsm.Effect{{Topic: "connector-finalize", Payload: []byte(id)}}
	if err := connectorMachine().Transition(ctx, tx, fsm.Request{ID: id, Event: "delete", Actor: "owner", Effects: effects}, nil); err != nil {
		return fmt.Errorf("connector delete transition: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("connector delete commit: %w", err)
	}
	return nil
}

func normalizeConnectorTarget(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	for _, r := range v {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func connectorScopeOf(id string) string { return "connector/" + id }

func marshalConnectorTools(tools any) json.RawMessage {
	raw, err := json.Marshal(tools)
	if err != nil || len(raw) == 0 {
		return json.RawMessage(`{}`)
	}
	return raw
}
