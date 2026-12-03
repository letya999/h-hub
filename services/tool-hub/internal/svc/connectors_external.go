package svc

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	mv1 "github.com/letya999/h-hub/contracts/model/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
)

const externalApproval = "external-connector/"

func connectorEgress(ctx context.Context, s *Server) (ev1.Client, error) {
	token, err := s.toks.Token(ctx, "egress-gateway")
	if err != nil {
		return ev1.Client{}, fmt.Errorf("tool egress token: %w", err)
	}
	return ev1.Client{HTTP: httpapi.NewClientTimeout(s.deps.EgressURL, token, 16*time.Second),
		Dispatch: ev1.DispatchSigner{Key: s.deps.SelfKey, Now: s.deps.Now}}, nil
}

func beginExternalConnector(ctx context.Context, s *Server, c toolCall, args thv1.ConnectorArgs, target string) (thv1.BeginConnectorResult, error) {
	client, err := connectorEgress(ctx, s)
	if err != nil {
		return thv1.BeginConnectorResult{}, err
	}
	req := ev1.CatalogReq{URL: args.Recipe, Source: args.Source, Auth: args.Auth, Endpoint: args.Endpoint, Reviewed: s.deps.ReviewedAccess}
	if err := req.SignReview(s.deps.SelfKey, s.deps.Now()); err != nil {
		return thv1.BeginConnectorResult{}, fmt.Errorf("prepare signed catalog request: %w", err)
	}
	draft, err := thv1.ReadCatalogDraft(ctx, client, req)
	if err != nil {
		return thv1.BeginConnectorResult{}, fmt.Errorf("prepare catalog draft: %w", err)
	}
	if len(draft.Endpoints) > 0 {
		return thv1.BeginConnectorResult{State: "choose_endpoint", Source: draft.Source, Endpoints: draft.Endpoints}, nil
	}
	review := thv1.ConnectorReview{Target: target, Passport: c.specDigest, Source: draft.Source, Recipe: draft.Recipe}
	installed, err := loadRecipe(ctx, s.db, draft.Recipe.Ref())
	if err == nil {
		if !installed.MatchesCatalogLaunch(draft.Recipe) {
			return thv1.BeginConnectorResult{}, herrors.ErrStale
		}
		review.Recipe, review.Installed = installed, true
	} else if herrors.CodeOf(err) != herrors.CodeNotFound {
		return thv1.BeginConnectorResult{}, err
	}
	return beginReviewedConnector(ctx, s, c, review)
}

func requestExternalReview(ctx context.Context, s *Server, c toolCall, review thv1.ConnectorReview) (thv1.BeginConnectorResult, error) {
	var out thv1.BeginConnectorResult
	p, err := externalProposal(locale.FromCode(c.language), review)
	if err != nil {
		return out, err
	}
	approval, err := ownerreq.ApproveHumanAction(s.oreq, ctx, c.claims, p)
	if err != nil {
		return out, fmt.Errorf("request connector review: %w", err)
	}
	return thv1.BeginConnectorResult{State: approval.State, Request: approval.Request, Deadline: approval.Deadline,
		Source: review.Source, Durable: true}, nil
}

func externalProposal(lang locale.Lang, in thv1.ConnectorReview) (ownerreq.ActionProposal, error) {
	raw, prompt, err := in.Preview(lang)
	if err != nil {
		return ownerreq.ActionProposal{}, fmt.Errorf("preview connector review: %w", err)
	}
	return ownerreq.ActionProposal{Durable: true, Group: externalApproval + in.Target + "/", Key: raw, Prompt: prompt}, nil
}

func reviewRights(ctx context.Context, s *Server, owner, space string, review thv1.ConnectorReview) (specView, error) {
	spec, err := connectorRights(ctx, s, owner, space, review.Passport)
	if err != nil {
		return spec, err
	}
	recipe := review.Recipe
	if review.Installed {
		recipe, err = loadRecipe(ctx, s.db, recipe.Ref())
		if err != nil {
			return spec, err
		}
		if recipe.Digest != review.Recipe.Digest {
			return spec, herrors.ErrStale
		}
	}
	if !recipe.Compatible() {
		return spec, herrors.New(herrors.CodeForbidden, "err.connector-launch-config")
	}
	if !thv1.ConnectorReviewGranted(recipe, review.Installed, spec.Grants.Allow) {
		return spec, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return spec, nil
}

func applyApprovedToolAction(ctx context.Context, s *Server, a ownerreq.ApprovedAction) (string, error) {
	if approved, ok := strings.CutPrefix(a.Key, connectorDeleteAction); ok {
		return applyConnectorDelete(ctx, s, a, approved)
	}
	if approved, ok := strings.CutPrefix(a.Key, connectorEditAction); ok {
		return applyConnectorEdit(ctx, s, a, approved)
	}
	raw, ok := strings.CutPrefix(a.Key, externalApproval)
	if !ok {
		return publishMemoryAction(s, ctx, a)
	}
	review, err := thv1.DecodeConnectorReview(raw)
	if err != nil {
		return "", fmt.Errorf("read approved connector review: %w", err)
	}
	result, err := connectReviewedImage(ctx, s, a, review)
	if errors.Is(err, errCredentialRefused) {
		return "channel.credential-refused", nil
	}
	switch herrors.CodeOf(err) {
	case herrors.CodeConflict, herrors.CodeInvalid, herrors.CodeForbidden, herrors.CodeStale, herrors.CodeNotFound:
		if review.Recipe.Access() != nil {
			if cleanup := cleanupCredentialApproval(ctx, s, a, review); cleanup != nil {
				return "", cleanup
			}
		}
		return "channel.connector-refused", nil
	}
	if err != nil {
		return "", err
	}
	return result, nil
}

func connectReviewedImage(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review thv1.ConnectorReview) (string, error) {
	spec, err := reviewRights(ctx, s, a.Owner, a.Space, review)
	if err != nil {
		return "", err
	}
	conn, err := reviewedSlot(ctx, s, a, review)
	if err != nil {
		return "", err
	}
	if conn.state == "live" {
		return thv1.ConnectorReadyMessage(spec.Tools, conn.target), awaitConnectorCatalog(ctx, s.db, conn.id)
	}
	if review.Recipe.Packaging.Endpoint != "" && review.Recipe.OAuth() == nil && !review.Installed {
		draft, err := thv1.DecodeRecipe(conn.draft)
		if err != nil {
			return "", fmt.Errorf("read remote connector draft: %w", err)
		}
		if draft.OAuth() != nil {
			return followConnectorOAuth(ctx, s, a, review, draft)
		}
	}
	if review.Scope() != "" {
		if err := awaitConnectorCredential(ctx, s, a, review, conn); err != nil {
			return "", err
		}
	}
	return activateReviewedConnector(ctx, s, a, review, conn)
}

func activateReviewedConnector(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review thv1.ConnectorReview, conn connectorRow) (string, error) {
	probe, err := probeConnector(ctx, s, conn, review.Recipe, review.Passport)
	if err != nil {
		var discovered *connectorOAuth
		if errors.As(err, &discovered) && !review.Installed && discovered.profile.Registration != "" {
			return stageConnectorOAuth(ctx, s, a, review, discovered.profile)
		}
		s.l.Error(ctx, "reviewed connector probe failed", err)
		return "channel.connector-probe-failed", failConnector(ctx, s.db, conn)
	}
	spec, err := reviewRights(ctx, s, conn.owner, conn.space, review)
	switch herrors.CodeOf(err) {
	case herrors.CodeForbidden, herrors.CodeStale, herrors.CodeNotFound:
		return "channel.connector-refused", failConnector(ctx, s.db, conn)
	}
	if err != nil {
		return "", err
	}
	if len(review.Recipe.Inventory.Tools) == 0 {
		return "channel.connector-review-tools", reviewDiscoveredTools(ctx, s, a, review, probe)
	}
	recipe := review.Recipe
	recipe.Inventory.Digest = probe.Inventory
	recipe.Digest = recipeDigest(recipe)
	if !review.Installed {
		probe.Recipe = &recipe
	}
	probe.Request = conn.request
	if err := persistConnectorActivation(ctx, s, probe); err != nil {
		return "", err
	}
	return thv1.ConnectorReadyMessage(spec.Tools, conn.target), awaitConnectorCatalog(ctx, s.db, conn.id)
}

func reviewedSlot(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review thv1.ConnectorReview) (connectorRow, error) {
	recipe := review.Recipe
	key := recipe.Ref()
	conn, err := connectorSlot(ctx, s.db, a.Owner, a.Space, review.Target)
	if herrors.CodeOf(err) == herrors.CodeNotFound && review.Prior == "" {
		if s.deps.Now().After(a.AcceptedAt.Add(time.Minute)) {
			return conn, herrors.ErrStale
		}
		draft, encodeErr := json.Marshal(recipe)
		if encodeErr != nil {
			return conn, fmt.Errorf("encode reviewed connector draft: %w", encodeErr)
		}
		conn, err = createConnector(ctx, s.db, connectorMachine(), connectorCreate{owner: a.Owner, space: a.Space,
			target: review.Target, key: key, request: a.Request, repository: review.Scope(),
			fields: strings.Join(review.Recipe.CredentialFieldIDs(), ","), draft: draft, now: s.deps.Now()})
	}
	if err != nil {
		return conn, err
	}
	if conn.key != key || conn.request != cmp.Or(review.Prior, a.Request) ||
		(conn.state != "pending" && conn.state != "live") {
		return conn, herrors.New(herrors.CodeConflict, "err.stale")
	}
	return authorizeConnectorOAuth(ctx, s, conn, review)
}

func reviewDiscoveredTools(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review thv1.ConnectorReview, probe connectorActivation) error {
	review, err := review.DiscoveredTools(a.Request, probe.Inventory, probe.Schemas)
	if err != nil {
		return fmt.Errorf("validate discovered connector tools: %w", err)
	}
	proposal, err := externalProposal(locale.FromCode(a.Language), review)
	if err != nil {
		return err
	}
	return ownerreq.FollowApproval(s.oreq, ctx, a, proposal) //nolint:wrapcheck // preserve owner request error
}

func probeRemoteConnector(ctx context.Context, s *Server, conn connectorRow, recipe thv1.Recipe, digest string) (connectorActivation, error) {
	client, err := connectorEgress(ctx, s)
	if err != nil {
		return connectorActivation{}, err
	}
	key := "connector-probe-" + conn.id
	probe, err := thv1.ProbeRemoteRecipe(ctx, recipe, client, connectorBinding(conn), key)
	if err != nil {
		return connectorActivation{}, fmt.Errorf("probe remote connector: %w", err)
	}
	if probe.OAuth != nil {
		return connectorActivation{}, &connectorOAuth{profile: probe.OAuth}
	}
	return connectorActivation{ID: conn.id, Inventory: probe.Inventory, Mapping: recipe.ToolMapping(conn.target), Schemas: probe.Schemas,
		Restart: sv1.RestartReq{Space: conn.space, Digest: digest, Key: key, CatalogChanged: true}}, nil
}

type egressCall struct {
	Recipe    thv1.Recipe
	Connector connectorRow
	Tool      string
	Args      json.RawMessage
}

func callEgressConnector(ctx context.Context, s *Server, receipt terminalCall, call egressCall) (json.RawMessage, error) {
	client, err := connectorEgress(ctx, s)
	if err != nil {
		return nil, err
	}
	if raw, found, err := terminalResult(s, ctx, receipt); found || err != nil {
		return raw, err
	}
	return recordToolEffect(ctx, s, receipt, func() (json.RawMessage, error) {
		if command := call.Recipe.Launch.Command; command != nil {
			return marshalJSON(client.RunCommand(ctx, *command, receipt.id))
		}
		res, err := client.RemoteMCP(ctx, ev1.RemoteReq{URL: call.Recipe.Packaging.Endpoint, Inventory: call.Connector.inventory,
			Authorization: call.Recipe.RemoteAuthorization(connectorBinding(call.Connector), false),
			Tool:          call.Tool, Arguments: call.Args}, receipt.id)
		if err != nil {
			return nil, fmt.Errorf("call reviewed MCP endpoint: %w", err)
		}
		return res.Result, nil
	})
}

func commandActivation(conn connectorRow, recipe thv1.Recipe, digest string) connectorActivation {
	return connectorActivation{ID: conn.id, Inventory: recipe.Digest,
		Mapping: recipe.ToolMapping(conn.target), Schemas: thv1.CommandSchemas(recipe),
		Restart: sv1.RestartReq{Space: conn.space, Digest: digest, Key: "connector-probe-" + conn.id, CatalogChanged: true}}
}

func verifyRecipeDraft(ctx context.Context, run string, recipe thv1.Recipe) error {
	model, ok := mv1.ForwardedRun(ctx)
	if !ok {
		return herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	raw, err := thv1.RecipeModelRequest(recipe)
	if err != nil {
		return fmt.Errorf("compose connector facts: %w", err)
	}
	selected, err := model.Complete(ctx, mv1.CompleteReq{Run: run, Request: raw})
	if err != nil {
		return fmt.Errorf("compose connector draft: %w", err)
	}
	if err := thv1.VerifyRecipeModelResponse(recipe, selected); err != nil {
		return fmt.Errorf("review connector recipe facts: %w", err)
	}
	return nil
}
