package svc

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/store"
)

const externalApproval = "external-connector/"

func connectorEgress(ctx context.Context, s *Server) (ev1.Client, error) {
	token, err := s.toks.Token(ctx, "egress-gateway")
	if err != nil {
		return ev1.Client{}, fmt.Errorf("tool egress token: %w", err)
	}
	wire := s.deps.Peer.Client(s.deps.EgressURL, "egress-gateway", token, 16*time.Second)
	return ev1.Client{HTTP: wire,
		Dispatch: ev1.DispatchSigner{Key: s.deps.SelfKey, Now: s.deps.Now}}, nil
}

func beginExternalConnector(ctx context.Context, s *Server, c toolCall, args thv1.ConnectorArgs, target string) (thv1.BeginConnectorResult, error) {
	recipes, err := installedRecipes(ctx, s.db)
	if err != nil {
		return thv1.BeginConnectorResult{}, err
	}
	if recipe, err := thv1.PublishedSourceRecipe(recipes, args); herrors.CodeOf(err) != herrors.CodeNotFound {
		if err != nil {
			return thv1.BeginConnectorResult{}, fmt.Errorf("match published connector source: %w", err)
		}
		return beginReviewedConnector(ctx, s, c, thv1.ConnectorReview{Target: target, Passport: c.specDigest, Recipe: recipe, Installed: true})
	}
	if repo, revision := thv1.GitSourceLink(args.Recipe); repo != "" {
		draft, err := gitRecipeDraft(ctx, s.db, repo, revision)
		if err == nil {
			review := thv1.ConnectorReview{Target: target, Passport: c.specDigest, Source: args.Recipe}
			return beginReviewedConnector(ctx, s, c, reviewForRevision(review, draft))
		}
		if herrors.CodeOf(err) != herrors.CodeNotFound {
			return thv1.BeginConnectorResult{}, err
		}
	}
	client, err := connectorEgress(ctx, s)
	if err != nil {
		return thv1.BeginConnectorResult{}, err
	}
	req := ev1.CatalogReq{URL: args.Recipe, Source: args.Source, Auth: args.Auth, Endpoint: args.Endpoint}
	review, options, err := thv1.ReadCatalogDraft(ctx, client, req, args.Proposal)
	if err != nil {
		var reason *herrors.Error
		if errors.As(err, &reason) && reason.Key == "err.connector-catalog-config" {
			return thv1.BeginConnectorResult{State: "needs_configuration", Source: review.Source, Facts: review.Facts,
				Hosts: review.Recipe.Network.Hosts, Reason: reason.Key, Error: httpapi.ErrorMessage(locale.FromCode(c.language), reason)}, nil
		}
		return thv1.BeginConnectorResult{}, fmt.Errorf("prepare catalog draft: %w", err)
	}
	if len(options) > 0 {
		return thv1.BeginConnectorResult{State: "choose_endpoint", Source: review.Source, Endpoints: options}, nil
	}
	review.Target, review.Passport = target, c.specDigest
	review.Lookalike = slices.ContainsFunc(recipes, func(r thv1.Recipe) bool { return thv1.CatalogLookalike(r.Name, review.Recipe.Name) })
	return beginRecipeDraft(ctx, s, c, review, true)
}

func gitRecipeDraft(ctx context.Context, db *sql.DB, repo, revision string) (recipeRevision, error) {
	drafts, err := catalogRecipes(ctx, db, recipeDraft)
	if err != nil {
		return recipeRevision{}, err
	}
	recipe, err := thv1.ReviewedGitRecipe(drafts, repo, revision)
	if err != nil {
		return recipeRevision{}, fmt.Errorf("match imported Git recipe: %w", err)
	}
	return recipeRevisionByRef(ctx, db, recipe.Ref())
}

func beginRecipeDraft(ctx context.Context, s *Server, c toolCall, review thv1.ConnectorReview, catalog bool) (thv1.BeginConnectorResult, error) {
	spec, err := connectorRights(ctx, s, c.claims.Owner, c.claims.Space, review.Passport)
	if err != nil {
		return thv1.BeginConnectorResult{}, err
	}
	revision, err := store.Transaction(ctx, s.db, func(tx *sql.Tx) (recipeRevision, error) {
		r, err := recordRecipeDraft(ctx, tx, recipeDraftInput{recipe: review.Recipe, now: s.deps.Now(), revision: true, catalog: catalog})
		if err == nil && r.state != recipePublished && !slices.Contains(spec.Grants.Allow, "connectors.review") {
			return r, herrors.New(herrors.CodeForbidden, "err.tool-denied")
		}
		return r, err
	})
	if err != nil {
		return thv1.BeginConnectorResult{}, fmt.Errorf("stage connector recipe: %w", err)
	}
	if revision.state != recipeDraft && revision.state != recipePublished {
		return thv1.BeginConnectorResult{}, herrors.ErrStale
	}
	return beginReviewedConnector(ctx, s, c, reviewForRevision(review, revision))
}

func reviewForRevision(review thv1.ConnectorReview, r recipeRevision) thv1.ConnectorReview {
	review.Recipe, review.Installed = r.recipe, r.state == recipePublished
	if r.state != recipePublished {
		review.DraftDigest, review.Changes = r.recipe.Digest, r.differences
	}
	return review
}

func requestExternalReview(ctx context.Context, s *Server, c toolCall, review thv1.ConnectorReview) (thv1.BeginConnectorResult, error) {
	if err := loadReviewBaseline(ctx, s.db, &review); err != nil {
		return thv1.BeginConnectorResult{}, err
	}
	p, err := externalProposal(locale.FromCode(c.language), review)
	if err != nil {
		return thv1.BeginConnectorResult{}, err
	}
	approval, err := ownerreq.ApproveHumanAction(s.oreq, ctx, c.claims, p)
	if err != nil {
		return thv1.BeginConnectorResult{}, fmt.Errorf("request connector review: %w", err)
	}
	return thv1.BeginConnectorResult{State: approval.State, Request: approval.Request, Deadline: approval.Deadline,
		Source: review.Source, Durable: true}, nil
}

func loadReviewBaseline(ctx context.Context, db *sql.DB, review *thv1.ConnectorReview) error {
	if len(review.Changes) == 0 {
		return nil
	}
	current, err := recipeRevisionByRef(ctx, db, review.Recipe.Ref())
	if err != nil {
		return err
	}
	base, err := loadRecipe(ctx, db, current.supersedes)
	if err != nil {
		return err
	}
	review.Baseline = &base
	return nil
}

func externalProposal(lang locale.Lang, in thv1.ConnectorReview) (ownerreq.ActionProposal, error) {
	raw, prompt, err := in.Preview(lang)
	if err != nil {
		return ownerreq.ActionProposal{}, fmt.Errorf("preview connector review: %w", err)
	}
	return ownerreq.ActionProposal{Durable: true, Group: externalApproval + in.Target + "/", Key: raw, Prompt: prompt}, nil
}

func reviewRights(ctx context.Context, s *Server, owner, space string, review *thv1.ConnectorReview) (specView, error) {
	spec, err := connectorRights(ctx, s, owner, space, review.Passport)
	if err != nil {
		return spec, err
	}
	if err := checkReviewRecipe(ctx, s.db, review); err != nil {
		return spec, err
	}
	if review.Retire {
		if !slices.Contains(spec.Grants.Allow, "connectors.review") {
			return spec, herrors.New(herrors.CodeForbidden, "err.tool-denied")
		}
		return spec, nil
	}
	if !review.Recipe.Compatible() {
		err := herrors.New(herrors.CodeForbidden, "err.connector-needs-review")
		err.Args = map[string]any{"part": "launch"}
		return spec, err
	}
	if !review.Installed && !slices.Contains(spec.Grants.Allow, "connectors.review") {
		return spec, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	if review.Installed {
		review.SelectConnectionTools(spec.Grants.Allow, spec.Tools.SelectsConnector(review.Target))
	}
	return spec, nil
}

func checkReviewRecipe(ctx context.Context, db *sql.DB, review *thv1.ConnectorReview) error {
	if !review.Installed && review.DraftDigest == "" {
		return nil
	}
	current, err := recipeRevisionByRef(ctx, db, review.Recipe.Ref())
	if err != nil {
		return err
	}
	if !review.Installed && current.matchesDraft(review.DraftDigest) {
		return nil
	}
	if !review.Installed || !reviewAllowsRevision(review, current.state) {
		return herrors.ErrStale
	}
	if thv1.OriginBound(review.Recipe) {
		return checkConfiguredReview(review, current.recipe)
	}
	if current.recipe.Digest != review.Recipe.Digest {
		return herrors.ErrStale
	}
	review.Recipe = current.recipe
	return nil
}

func reviewAllowsRevision(review *thv1.ConnectorReview, state string) bool {
	return state == recipePublished || review.Rotates != "" || review.Retire && state == "retired"
}

func checkConfiguredReview(review *thv1.ConnectorReview, template thv1.Recipe) error {
	if review.Recipe.Access() == nil {
		return herrors.ErrStale
	}
	bound, err := thv1.BindRecipeOrigin(template, review.Recipe.Access().Destination.Origin)
	if err != nil || bound.ContentDigest() != review.Recipe.ContentDigest() {
		return herrors.ErrStale
	}
	review.OriginTemplate = &template
	return nil
}

func applyApprovedToolAction(ctx context.Context, s *Server, a ownerreq.ApprovedAction) (string, error) {
	if approved, ok := strings.CutPrefix(a.Key, connectorDeleteAction); ok {
		return applyConnectorDelete(ctx, s, a, approved)
	}
	if approved, ok := strings.CutPrefix(a.Key, connectorEditAction); ok {
		return applyConnectorEdit(ctx, s, a, approved)
	}
	if approved, ok := strings.CutPrefix(a.Key, connectorWriteAction); ok {
		return applyConnectorWrite(ctx, s, a, approved)
	}
	raw, ok := strings.CutPrefix(a.Key, externalApproval)
	if !ok {
		return publishMemoryAction(s, ctx, a)
	}
	return applyExternalConnector(ctx, s, a, raw)
}

func applyExternalConnector(ctx context.Context, s *Server, a ownerreq.ApprovedAction, raw string) (string, error) {
	review, err := thv1.DecodeConnectorReview(raw)
	if err != nil {
		return "", fmt.Errorf("read approved connector review: %w", err)
	}
	a.Language = cmp.Or(string(review.Language), a.Language)
	if review.Retire {
		return applyRecipeRetirement(ctx, s, a, review)
	}
	result, err := connectReviewedImage(ctx, s, a, &review)
	if errors.Is(err, errCredentialRefused) {
		return "channel.credential-refused", nil
	}
	if err != nil {
		s.l.Error(ctx, "connector begin application", err)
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

func connectReviewedImage(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review *thv1.ConnectorReview) (string, error) {
	spec, err := reviewRights(ctx, s, a.Owner, a.Space, review)
	if err != nil {
		return "", err
	}
	if thv1.OriginPending(review.Recipe) {
		template := review.Recipe
		origin, err := awaitConnectorOrigin(ctx, s, a, *review)
		if err != nil {
			return "", err
		}
		review.Recipe, err = thv1.BindRecipeOrigin(template, origin)
		if err != nil {
			return "", fmt.Errorf("bind configured connector origin: %w", err)
		}
		review.OriginTemplate = &template
	}
	conn, err := reserveReviewedBuild(ctx, s, a, review, func(lock wv1.PackageLock) (string, error) {
		return buildConnectorPackage(ctx, s, lock)
	})
	if err != nil {
		return "", err
	}
	if conn.state == "live" {
		return finishConnectorAttempt(ctx, s, conn, thv1.ConnectorReadyMessage(spec.Tools, conn.target, spec.Grants.Allow))
	}
	if !review.DiscoversOAuth() {
		return continueConnectorAttempt(ctx, s, a, *review, conn)
	}
	draft, err := thv1.DecodeRecipe(conn.draft)
	if err != nil {
		return "", fmt.Errorf("read remote connector draft: %w", err)
	}
	if draft.OAuth() == nil {
		return continueConnectorAttempt(ctx, s, a, *review, conn)
	}
	if conn.attempt.stage == "awaiting-review" {
		return "channel.connector-oauth-review", nil
	}
	outcome, err := followConnectorOAuth(ctx, s, a, *review, draft)
	return awaitAttemptReview(ctx, s, &conn.attempt, outcome, err)
}

func continueConnectorAttempt(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review thv1.ConnectorReview, conn connectorRow) (string, error) {
	if conn.attempt.stage == "awaiting-review" {
		return "channel.connector-review-tools", nil
	}
	if review.Scope() != "" {
		err := awaitConnectorCredential(ctx, s, a, review, &conn)
		if errors.Is(err, errCredentialRefused) {
			return "channel.credential-refused", stepConnectorAttempt(ctx, s, &conn.attempt, attemptStep{event: "cancel", next: "cancelled"})
		}
		if err != nil {
			return "", err
		}
	}
	return activateReviewedConnector(ctx, s, a, review, conn)
}

func activateReviewedConnector(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review thv1.ConnectorReview, conn connectorRow) (string, error) {
	if err := checkpointCredentialAttempt(ctx, s, &conn.attempt, "ready"); err != nil {
		return "", err
	}
	probe, err := probeConnector(ctx, s, conn, review.Recipe, review.Passport)
	if err != nil {
		var discovered *connectorOAuth
		if errors.As(err, &discovered) && !review.Installed && discovered.profile.Registration != "" {
			outcome, err := stageConnectorOAuth(ctx, s, a, review, discovered.profile)
			return awaitAttemptReview(ctx, s, &conn.attempt, outcome, err)
		}
		s.l.Error(ctx, "reviewed connector probe failed", err)
		return "", pauseFailedAttempt(ctx, s, &conn.attempt)
	}
	spec, err := reviewRights(ctx, s, conn.owner, conn.space, &review)
	switch herrors.CodeOf(err) {
	case herrors.CodeForbidden, herrors.CodeStale, herrors.CodeNotFound:
		return "channel.connector-refused", stepConnectorAttempt(ctx, s, &conn.attempt,
			attemptStep{event: "cancel", next: "cancelled", save: func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
				return failConnector(ctx, tx, conn)
			}})
	}
	if err != nil {
		return "", err
	}
	if len(review.Recipe.Inventory.Tools) == 0 {
		return awaitAttemptReview(ctx, s, &conn.attempt, "channel.connector-review-tools", reviewDiscoveredTools(ctx, s, a, review, probe))
	}
	recipe := review.Recipe
	if review.OriginTemplate != nil {
		recipe = *review.OriginTemplate
	}
	recipe.Inventory.Digest = probe.Inventory
	recipe.Digest = recipe.ContentDigest()
	probe.RecipeKey = review.Recipe.Ref()
	if !review.Installed {
		probe.Publication = &recipePublication{recipe: recipe, draftDigest: review.DraftDigest,
			reviewer: a.Owner, grants: spec.Grants.Allow, now: s.deps.Now()}
	}
	probe.Request = conn.request
	if err := persistConnectorActivation(ctx, s, probe); err != nil {
		return "", err
	}
	return finishConnectorAttempt(ctx, s, conn, thv1.ConnectorReadyMessage(spec.Tools, conn.target, spec.Grants.Allow))
}

func applyRecipeRetirement(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review thv1.ConnectorReview) (string, error) {
	_, err := reviewRights(ctx, s, a.Owner, a.Space, &review)
	if err == nil {
		err = store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error {
			return retireRecipe(ctx, tx, review.Recipe.Ref(), a.Owner, s.deps.Now())
		})
	}
	switch herrors.CodeOf(err) {
	case herrors.CodeForbidden, herrors.CodeStale, herrors.CodeConflict, herrors.CodeNotFound:
		return "channel.connector-refused", nil
	}
	if err != nil {
		return "", fmt.Errorf("retire recipe after approval: %w", err)
	}
	return "channel.connector-recipe-retired", nil
}

func reviewedSlot(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review thv1.ConnectorReview) (connectorRow, error) {
	recipe := review.Recipe
	key := recipe.Ref()
	conn, err := connectorSlot(ctx, s.db, a.Owner, a.Space, review.Target)
	if herrors.CodeOf(err) == herrors.CodeNotFound && review.Prior == "" {
		draft, encodeErr := json.Marshal(recipe)
		if encodeErr != nil {
			return conn, fmt.Errorf("encode reviewed connector draft: %w", encodeErr)
		}
		conn, err = createConnector(ctx, s.db, connectorMachine(), connectorCreate{owner: a.Owner, space: a.Space,
			target: review.Target, key: key, request: a.Request, credentialScope: review.Scope(),
			fields: strings.Join(review.Recipe.CredentialFieldIDs(), ","), draft: draft, now: s.deps.Now(), deadline: a.Deadline})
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
	review, err := review.DiscoveredTools(a.Request, probe.Inventory, probe.Schemas, probe.Descriptions, probe.ReadOnly)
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
	key := conn.probeKey()
	probe, err := thv1.ProbeRemoteRecipe(ctx, recipe, client, connectorBinding(conn), key)
	if err != nil {
		return connectorActivation{}, fmt.Errorf("probe remote connector: %w", err)
	}
	if probe.OAuth != nil {
		return connectorActivation{}, &connectorOAuth{profile: probe.OAuth}
	}
	return connectorActivation{ID: conn.id, Inventory: probe.Inventory, Mapping: recipe.ToolMapping(conn.target), Schemas: probe.Schemas, Descriptions: probe.Descriptions, ReadOnly: probe.ReadOnly,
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
	if raw, found, err := terminalResult(s.db, ctx, receipt); found || err != nil {
		return raw, err
	}
	return recordToolEffect(ctx, s, receipt, func() (json.RawMessage, error) {
		return thv1.CallConnectorPeer(ctx, client, thv1.ConnectorPeerCall{Recipe: call.Recipe, Binding: connectorBinding(call.Connector),
			Tool: call.Tool, Inventory: call.Connector.inventory, Args: call.Args}, receipt.id)
	})
}
