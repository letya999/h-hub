package svc

import (
	"context"
	"fmt"
	"net/http"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func openConnectorPeer(ctx context.Context, s *Server, conn connectorRow, in connectorWorkerCall) (*http.Server, error) {
	client, err := connectorEgress(ctx, s)
	if err != nil {
		return nil, err
	}
	return ev1.OpenWorkerBridge(ctx, ev1.WorkerBridge{Slot: in.worker.SocketSlot, Key: in.key}, //nolint:wrapcheck // useConnectorPeer labels the bridge failure
		func(request context.Context, route, query string) (ev1.ConnectorReadResp, error) {
			latest, err := connectorByID(request, s.db, conn.id)
			if err != nil {
				return ev1.ConnectorReadResp{}, err
			}
			if latest.state != conn.state || latest.request != conn.request {
				return ev1.ConnectorReadResp{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
			}
			call := ev1.ConnectorReadReq{Binding: thv1.ConnectorOperationBinding(in.recipe, connectorBinding(conn), in.actual), Access: *in.recipe.Access(), Route: route, Query: query}
			return client.ConnectorRead(request, call, in.key)
		}, func(err error) { s.l.Error(ctx, "connector peer bridge", err) })
}

func useConnectorPeer(ctx context.Context, s *Server, conn connectorRow, in connectorWorkerCall, use func() error) error {
	if in.recipe.Access() == nil {
		return use()
	}
	bridge, err := openConnectorPeer(ctx, s, conn, in)
	if err != nil {
		return fmt.Errorf("open connector peer bridge: %w", err)
	}
	defer bridge.Close() //nolint:errcheck // close removes the ephemeral socket
	return use()
}
