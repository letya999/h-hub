package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/store"
)

type connectorOAuth struct{ profile *ev1.RemoteOAuth }

func (*connectorOAuth) Error() string { return "remote MCP requires approved sign-in" }

func stageConnectorOAuth(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review thv1.ConnectorReview, p *ev1.RemoteOAuth) (string, error) {
	conn, err := connectorSlot(ctx, s.db, a.Owner, a.Space, review.Target)
	if err != nil {
		return "", err
	}
	if conn.request != a.Request || p.Resource != review.Recipe.Packaging.Endpoint {
		return "", herrors.ErrStale
	}
	draft := review.Recipe
	draft.SetOAuth(p)
	raw, err := json.Marshal(draft)
	if err != nil {
		return "", fmt.Errorf("encode reviewed remote draft: %w", err)
	}
	if err := recordConnectorOAuth(ctx, s, conn, raw, ""); err != nil {
		return "", err
	}
	return followConnectorOAuth(ctx, s, a, review, draft)
}

func followConnectorOAuth(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review thv1.ConnectorReview, draft thv1.Recipe) (string, error) {
	review.Prior, review.Recipe = a.Request, draft
	proposal, err := externalProposal(locale.FromCode(a.Language), review)
	if err != nil {
		return "", err
	}
	return "channel.connector-oauth-review", ownerreq.FollowApproval(s.oreq, ctx, a, proposal) //nolint:wrapcheck // preserve request conflict
}

func authorizeConnectorOAuth(ctx context.Context, s *Server, conn connectorRow, review thv1.ConnectorReview) (connectorRow, error) {
	scope := review.Scope()
	if conn.credentialScope == scope || (review.Recipe.Packaging.Endpoint != "" && scope == "" && !review.Installed) {
		return conn, nil
	}
	if !review.MatchesOAuthDraft(conn.draft) || conn.state != "pending" || conn.credentialScope != "" {
		return conn, herrors.ErrStale
	}
	if err := recordConnectorOAuth(ctx, s, conn, conn.draft, scope); err != nil {
		return conn, err
	}
	conn.credentialScope = scope
	return conn, nil
}

func recordConnectorOAuth(ctx context.Context, s *Server, conn connectorRow, draft []byte, scope string) error {
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // preserve stale review conflict
		req := fsm.Request{ID: conn.id, Event: "review-oauth", Actor: "tool-hub", At: s.deps.Now()}
		return connectorMachine().Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
			var id string
			err := tx.QueryRowContext(ctx, `UPDATE connectors SET draft=$1,credential_scope=$2 WHERE id=$3
				AND request_id=$4 AND credential_scope='' AND draft=$5 RETURNING id`, draft, scope, conn.id, conn.request, conn.draft).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				return herrors.ErrStale
			}
			if err != nil {
				return fmt.Errorf("write remote OAuth review: %w", err)
			}
			return nil
		})
	})
}
