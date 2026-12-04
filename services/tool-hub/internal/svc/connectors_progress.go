package svc

import (
	"context"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func connectorProgress(ctx context.Context, s *Server, req cv1.FormProgressReq) (cv1.ConnectorFormState, error) {
	conn, err := connectorByID(ctx, s.db, req.Binding.Pin.Connector)
	if herrors.CodeOf(err) == herrors.CodeNotFound || err == nil && connectorBinding(conn) != req.Binding {
		return cv1.ConnectorFormState{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if err != nil {
		return cv1.ConnectorFormState{}, err
	}
	a, err := latestConnectorAttempt(ctx, s.db, conn.id)
	if req.Retry {
		a, err = retryConnectorAttempt(ctx, s, conn.id, req.Revision)
	}
	if err != nil && (req.Retry || herrors.CodeOf(err) != herrors.CodeNotFound) {
		return cv1.ConnectorFormState{}, err
	}
	out := cv1.ConnectorFormState{State: conn.state}
	if a.id != 0 {
		out.Attempt = &cv1.ConnectorAttemptProgress{State: a.stage, Revision: a.id, ExpiresAt: a.expires.Unix(), NextActor: attemptActors[a.stage]}
		out.State = out.Attempt.Activation(conn.state)
		return out, nil
	}
	if conn.state == "live" {
		wait, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		defer cancel()
		if err := awaitConnectorCatalog(wait, s.db, conn.id); err != nil {
			out.State = "pending"
		}
	}
	return out, nil
}
