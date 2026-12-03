//go:build hhubdb

package svc

import (
	"encoding/json"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestConnectorLaunchRetryRetainsTheVerifiedBinding(t *testing.T) {
	t.Parallel()
	ctx, db := toolDB(t)
	s := &Server{db: db, deps: Deps{Now: time.Now}}
	access := &ev1.ConnectorAccess{RemoteEndpoint: "https://fixture.example/mcp", Headers: map[string]string{"Authorization": "key"}}
	recipe := thv1.Recipe{Registry: "remote", Name: "fixture", Version: "1", Transport: "streamable-http",
		Packaging:    thv1.RecipePackaging{Kind: "remote", Endpoint: access.RemoteEndpoint},
		Requirements: []thv1.RecipeRequirement{thv1.HTTPRequirement(access, "")}}
	draft, err := json.Marshal(recipe)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := createConnector(ctx, db, connectorMachine(), connectorCreate{owner: "owner", space: "space",
		target: "fixture", key: recipe.Ref(), request: "request-verified", repository: access.Scope(), fields: "key", draft: draft, now: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	req := cv1.FormProgressReq{Binding: connectorBinding(conn), Retry: true}
	if err := transitionLaunch(ctx, s, conn, "launch-failed"); err != nil {
		t.Fatal(err)
	}
	foreign := req
	foreign.Binding.Owner = "another-owner"
	if _, err := connectorProgress(ctx, s, foreign); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("foreign owner could retry a launch: %v", err)
	}
	if result, err := connectorProgress(ctx, s, req); err != nil || result.State != "pending" {
		t.Fatalf("verified user could not retry a launch: %+v %v", result, err)
	}
	if _, err := connectorProgress(ctx, s, req); herrors.CodeOf(err) != herrors.CodeStale {
		t.Fatalf("two retries advanced the attempt: %v", err)
	}
	latest, err := connectorByID(ctx, db, conn.id)
	if err != nil || connectorBinding(latest) != req.Binding {
		t.Fatalf("retry changed the verified binding: %v", err)
	}
}
