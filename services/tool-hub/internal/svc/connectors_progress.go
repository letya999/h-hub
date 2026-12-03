package svc

import (
	"context"
	"database/sql"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

func connectorProgress(ctx context.Context, s *Server, req cv1.FormProgressReq) (cv1.ConnectorFormState, error) {
	conn, err := connectorByID(ctx, s.db, req.Binding.Pin.Connector)
	if herrors.CodeOf(err) == herrors.CodeNotFound || err == nil && connectorBinding(conn) != req.Binding {
		return cv1.ConnectorFormState{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if err != nil {
		return cv1.ConnectorFormState{}, err
	}
	if req.Retry {
		if conn.state != "launch-failed" {
			return cv1.ConnectorFormState{}, herrors.ErrStale
		}
		return cv1.ConnectorFormState{State: "pending"}, transitionLaunch(ctx, s, conn, "retry-launch")
	}
	if conn.state == "live" {
		wait, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		defer cancel()
		if err := awaitConnectorCatalog(wait, s.db, conn.id); err != nil {
			conn.state = "pending"
		}
	}
	return cv1.ConnectorFormState{State: conn.state}, nil
}

func transitionLaunch(ctx context.Context, s *Server, conn connectorRow, event string) error {
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // retains the transition refusal
		return connectorMachine().Transition(ctx, tx, fsm.Request{ID: conn.id, Event: event, Actor: "connector", At: s.deps.Now()}, nil)
	})
}

func retainFailedLaunch(ctx context.Context, s *Server, conn connectorRow) (string, error) {
	if conn.repository == "" {
		return "channel.connector-probe-failed", failConnector(ctx, s.db, conn)
	}
	if err := transitionLaunch(ctx, s, conn, "launch-failed"); err != nil {
		return "", err
	}
	return "", ownerreq.ErrAwaitingExternalInput
}
