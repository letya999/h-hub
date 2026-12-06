package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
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
	if in.Action == "retry" {
		conn.attempt, err = latestConnectorAttempt(ctx, s.db, conn.id)
		if err != nil {
			return out, err
		}
		if conn.attempt.stage != "failed" || !conn.attempt.expires.After(s.deps.Now()) {
			return out, herrors.ErrStale
		}
	}
	p, err := connectorEditProposal(conn, in.Action, c.specDigest, locale.FromCode(c.language))
	if err != nil {
		return out, err
	}
	approval, err := ownerreq.ApproveHumanAction(s.oreq, ctx, c.claims, p)
	if err != nil {
		return out, fmt.Errorf("approve connector edit: %w", err)
	}
	return thv1.BeginConnectorResult{ID: conn.id, State: approval.State, Request: approval.Request, Deadline: approval.Deadline, Durable: true}, nil
}

func editAllowed(c connectorRow, action string) bool {
	return thv1.ConnectorEditAllowed(action, c.state, c.credentialScope != "", len(c.draft) > 0)
}

func offerFreshCredentialForm(ctx context.Context, s *Server, a ownerreq.ApprovedAction, conn connectorRow, passport string) error {
	proposal, err := connectorEditProposal(conn, "resend", passport, locale.FromCode(a.Language))
	if err != nil {
		return err
	}
	if err := ownerreq.FollowApproval(s.oreq, ctx, a, proposal); err != nil {
		return fmt.Errorf("offer form reissue after browser refusal: %w", err)
	}
	return errCredentialRefused
}

func connectorEditProposal(conn connectorRow, action, passport string, lang locale.Lang) (ownerreq.ActionProposal, error) {
	raw, err := json.Marshal(thv1.ConnectorEdit{ID: conn.id, Action: action, Passport: passport, Prior: conn.request, Revision: conn.attempt.id})
	if err != nil {
		return ownerreq.ActionProposal{}, fmt.Errorf("encode connector edit: %w", err)
	}
	return ownerreq.ActionProposal{Durable: true, Group: connectorEditAction + conn.id + "/", Key: string(raw),
		Prompt: locale.T(lang, "tool.connector-"+action, "target", conn.target)}, nil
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
	if edit.Action == "retry" {
		return retryApprovedConnector(ctx, s, conn, edit)
	}
	if conn.request == a.Request && conn.state == "live" {
		return "channel.connector-ready", awaitConnectorCatalog(ctx, s.db, conn.id)
	}
	if !editAllowed(conn, edit.Action) || !slices.Contains([]string{edit.Prior, a.Request}, conn.request) {
		conn.request = a.Request
		return "channel.connector-refused", closeConnectorSecret(ctx, s, conn)
	}
	return executeConnectorEdit(ctx, s, a, conn, edit)
}

func retryApprovedConnector(ctx context.Context, s *Server, conn connectorRow, edit thv1.ConnectorEdit) (string, error) {
	if conn.request != edit.Prior || !editAllowed(conn, "retry") {
		return "channel.connector-refused", nil
	}
	_, err := retryConnectorAttempt(ctx, s, conn.id, edit.Revision)
	if herrors.CodeOf(err) == herrors.CodeStale {
		return "channel.connector-refused", nil
	}
	return "channel.connector-retrying", err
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
	if review.Scope() == "" || conn.credentialScope != review.Scope() {
		return "channel.connector-refused", nil
	}
	if edit.Action == "resend" {
		return resumeReissuedForm(ctx, s, a, conn, review)
	}
	next := conn
	next.request = a.Request
	if err := awaitConnectorCredential(ctx, s, a, review, &next); err != nil {
		if errors.Is(err, errCredentialRefused) {
			return "channel.credential-refused", nil
		}
		return "", err
	}
	return "channel.connector-rotated", switchConnectorCredential(ctx, s, conn, next.request, "rotate")
}

func resumeReissuedForm(ctx context.Context, s *Server, a ownerreq.ApprovedAction, conn connectorRow, review thv1.ConnectorReview) (string, error) {
	r, err := recipeRevisionByRef(ctx, s.db, conn.key)
	if err != nil {
		return "", err
	}
	if r.state == recipeDraft {
		review.DraftDigest, review.Changes = r.recipe.Digest, r.differences
		if review.Recipe.OriginSetup == "bound" && r.recipe.OriginSetup == "required" {
			review.OriginTemplate = &r.recipe
		}
	} else {
		review.Installed = true
		if _, err := reviewRights(ctx, s, a.Owner, a.Space, &review); err != nil {
			return "", err
		}
	}
	if conn.request != a.Request {
		if err := reissueConnectorForm(ctx, s, conn, a.Request); err != nil {
			return "", err
		}
	}
	next, err := reserveReviewedBuild(ctx, s, a, &review, func(lock wv1.PackageLock) (string, error) {
		return buildConnectorPackage(ctx, s, lock)
	})
	if err != nil {
		return "", err
	}
	return continueConnectorAttempt(ctx, s, a, review, next)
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
		return liveConnectorRecipe(ctx, db, conn)
	}
	return thv1.DecodeRecipe(conn.draft) //nolint:wrapcheck // the recipe codec labels invalid data
}

func liveConnectorRecipe(ctx context.Context, db *sql.DB, conn connectorRow) (thv1.Recipe, error) {
	template, err := loadRecipe(ctx, db, conn.key)
	if err != nil || template.OriginSetup != "required" {
		return template, err
	}
	bound, err := thv1.DecodeRecipe(conn.draft)
	if err != nil || bound.OriginSetup != "bound" || bound.Access() == nil {
		return thv1.Recipe{}, herrors.ErrStale
	}
	effective, err := thv1.BindRecipeOrigin(template, bound.Access().Origin)
	if err != nil {
		return thv1.Recipe{}, fmt.Errorf("load configured connector origin: %w", err)
	}
	if effective.Access().Scope() != conn.credentialScope {
		return thv1.Recipe{}, herrors.ErrStale
	}
	return effective, nil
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
