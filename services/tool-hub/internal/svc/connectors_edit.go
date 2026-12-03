package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/store"
)

const connectorEditAction = "edit-connector/"
const connectorRetireAccess = "connector-retire-access"

func proposeConnectorEdit(ctx context.Context, s *Server, c toolCall, in thv1.ConnectorArgs) (thv1.BeginConnectorResult, error) {
	var out thv1.BeginConnectorResult
	conn, err := connectorSlot(ctx, s.db, c.claims.Owner, c.claims.Space, thv1.ConnectorTarget(in.Target))
	if err != nil {
		return out, err
	}
	if !editAllowed(conn, in.Action) {
		return out, herrors.New(herrors.CodeConflict, "err.machine-state")
	}
	raw, err := json.Marshal(thv1.ConnectorEdit{ID: conn.id, Action: in.Action, Passport: c.specDigest, Prior: conn.request})
	if err != nil {
		return out, fmt.Errorf("encode connector edit: %w", err)
	}
	p := ownerreq.ActionProposal{Durable: true, Group: connectorEditAction + conn.id + "/", Key: string(raw),
		Prompt: locale.T(locale.FromCode(c.language), "tool.connector-"+in.Action, "target", conn.target)}
	approval, err := ownerreq.ApproveHumanAction(s.oreq, ctx, c.claims, p)
	if err != nil {
		return out, fmt.Errorf("approve connector edit: %w", err)
	}
	return thv1.BeginConnectorResult{ID: conn.id, State: approval.State, Request: approval.Request, Deadline: approval.Deadline, Durable: true}, nil
}

func editAllowed(c connectorRow, action string) bool {
	return thv1.ConnectorEditAllowed(action, c.state, c.repository != "", len(c.draft) > 0)
}

func applyConnectorEdit(ctx context.Context, s *Server, a ownerreq.ApprovedAction, raw string) (string, error) {
	edit, err := thv1.DecodeConnectorEdit(raw)
	if err != nil {
		return "", fmt.Errorf("decode approved connector edit: %w", err)
	}
	_, err = connectorRights(ctx, s, a.Owner, a.Space, edit.Passport)
	if herrors.CodeOf(err) == herrors.CodeForbidden {
		return "channel.connector-refused", nil
	}
	if err != nil {
		return "", err
	}
	conn, err := connectorByID(ctx, s.db, edit.ID)
	if err != nil {
		return "", err
	}
	if conn.owner != a.Owner || conn.space != a.Space {
		return "channel.connector-refused", nil
	}
	if conn.request == a.Request && conn.state == "live" {
		return "channel.connector-ready", awaitConnectorCatalog(ctx, s.db, conn.id)
	}
	if !editAllowed(conn, edit.Action) || conn.request != edit.Prior && conn.request != a.Request {
		conn.request = a.Request
		return "channel.connector-refused", closeConnectorSecret(ctx, s, conn)
	}
	return executeConnectorEdit(ctx, s, a, conn, edit)
}

func executeConnectorEdit(ctx context.Context, s *Server, a ownerreq.ApprovedAction, conn connectorRow, edit thv1.ConnectorEdit) (string, error) {
	recipe, err := editRecipe(ctx, s.db, conn)
	if err != nil {
		return "", err
	}
	review := thv1.ConnectorReview{Target: conn.target, Passport: edit.Passport, Recipe: recipe, Installed: edit.Action == "rotate"}
	if review.Installed {
		review.Rotates = conn.request
	}
	if edit.Action == "restart" {
		return "channel.connector-restarted", restartConnector(ctx, s, conn, review, a.Request)
	}
	if review.Scope() == "" || conn.repository != review.Scope() {
		return "channel.connector-refused", nil
	}
	if edit.Action == "resend" && conn.request != a.Request {
		if err := reissueConnectorForm(ctx, s, conn, a.Request); err != nil {
			return "", err
		}
		conn.request = a.Request
	}
	next := conn
	next.request = a.Request
	if err := awaitConnectorCredential(ctx, s, a, review, next); err != nil {
		if errors.Is(err, errCredentialRefused) {
			return "channel.credential-refused", nil
		}
		return "", err
	}
	if edit.Action == "resend" {
		return activateReviewedConnector(ctx, s, a, review, next)
	}
	return "channel.connector-rotated", switchConnectorCredential(ctx, s, conn, next.request, "rotate")
}

func reissueConnectorForm(ctx context.Context, s *Server, conn connectorRow, next string) error {
	broker, err := connectorBroker(ctx, s)
	if err != nil {
		return err
	}
	if err := broker.RetireConnectorForm(ctx, connectorBinding(conn)); err != nil {
		return fmt.Errorf("retire old form before reissue: %w", err)
	}
	return switchConnectorCredential(ctx, s, conn, next, "reissue")
}

func editRecipe(ctx context.Context, db *sql.DB, conn connectorRow) (thv1.Recipe, error) {
	if conn.state == "live" {
		return loadRecipe(ctx, db, conn.key)
	}
	return thv1.DecodeRecipe(conn.draft) //nolint:wrapcheck // the recipe codec labels invalid data
}

func switchConnectorCredential(ctx context.Context, s *Server, conn connectorRow, next, event string) error {
	effect := fsm.Effect{Topic: connectorRetireAccess, Payload: []byte(conn.request)}
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // preserve stale transition
		req := fsm.Request{ID: conn.id, Event: event, Actor: "owner", At: s.deps.Now(), Effects: []fsm.Effect{effect}}
		return connectorMachine().Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
			res, err := tx.ExecContext(ctx, `UPDATE connectors SET request_id=$1 WHERE id=$2 AND request_id=$3`, next, conn.id, conn.request)
			if err != nil {
				return fmt.Errorf("switch connector credential: %w", err)
			}
			n, err := res.RowsAffected()
			if err != nil {
				return fmt.Errorf("read credential switch result: %w", err)
			}
			if n != 1 {
				return herrors.ErrStale
			}
			return nil
		})
	})
}
