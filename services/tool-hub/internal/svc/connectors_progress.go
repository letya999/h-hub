package svc

import (
	"context"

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
	if err != nil {
		return cv1.ConnectorFormState{}, err
	}
	progress := &cv1.ConnectorAttemptProgress{State: a.stage, Revision: a.id, ExpiresAt: a.deadline.Unix(), NextActor: attemptStages[a.stage].Actor}
	return cv1.ConnectorFormState{State: progress.Activation(conn.state), Attempt: progress}, nil
}
