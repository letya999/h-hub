package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	channelv1 "github.com/letya999/h-hub/contracts/channel/v1"
	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/locale"
)

const credentialFormTTL = 4 * time.Minute

var errCredentialRefused = errors.New("connector credential was refused or expired")

func beginReviewedConnector(ctx context.Context, s *Server, c toolCall, review thv1.ConnectorReview) (thv1.BeginConnectorResult, error) {
	var out thv1.BeginConnectorResult
	if _, err := reviewRights(ctx, s, c.claims.Owner, c.claims.Space, &review); err != nil {
		return out, err
	}
	current, err := connectorSlot(ctx, s.db, c.claims.Owner, c.claims.Space, review.Target)
	if err == nil {
		if current.key == review.Recipe.Ref() && current.repository == review.Scope() && current.state == "live" {
			return thv1.BeginConnectorResult{ID: current.id, State: "live", Inventory: current.inventory}, nil
		}
		return out, herrors.New(herrors.CodeConflict, "err.machine-state")
	}
	if herrors.CodeOf(err) != herrors.CodeNotFound {
		return out, err
	}
	if err := thv1.ComposePendingConnectorDraft(ctx, c.claims.Run, review, completeConnectorModel); err != nil {
		return out, fmt.Errorf("compose reviewed connector draft: %w", err)
	}
	return requestExternalReview(ctx, s, c, review)
}

func connectorBinding(conn connectorRow) cv1.ConnectorBinding {
	return thv1.PinConnectorBinding(cv1.ConnectorBinding{Request: conn.request, Owner: conn.owner, Space: conn.space,
		Recipe: conn.key, Scope: conn.repository, Fields: conn.fields}, conn.id, conn.draft)
}

func connectorBroker(ctx context.Context, s *Server) (cv1.Client, error) {
	token, err := s.toks.Token(ctx, "credential-broker")
	if err != nil {
		return cv1.Client{}, fmt.Errorf("connector broker token: %w", err)
	}
	wire := s.deps.Peer.Client(s.deps.BrokerURL, "credential-broker", token, 5*time.Second)
	return cv1.Client{T: cv1.HTTP{C: wire}}, nil
}

func awaitConnectorCredential(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review thv1.ConnectorReview, conn connectorRow) error {
	broker, err := connectorBroker(ctx, s)
	if err != nil {
		return err
	}
	binding := connectorBinding(conn)
	state, err := broker.ConnectorFormState(ctx, binding)
	if herrors.CodeOf(err) == herrors.CodeNotFound {
		state.State = "open"
	} else if err != nil {
		return fmt.Errorf("get connector credential state: %w", err)
	}
	if state.State == "pending" {
		state, err = verifyConnectorCredential(ctx, s, broker, review, cv1.SettleConnectorFormReq{Binding: binding, Revision: state.Revision})
		if err != nil {
			return err
		}
	}
	switch state.State {
	case "pending", "uncertain":
		return ownerreq.ErrAwaitingExternalInput
	case "open":
		if s.deps.Now().Before(a.AcceptedAt.Add(credentialFormTTL)) {
			return sendConnectorForm(ctx, s, a, conn, review)
		}
	}
	if state.State == "ready" {
		return nil
	}
	if err := closeConnectorForm(ctx, s, binding.Request); err != nil {
		return err
	}
	if err := forgetConnectorCredential(ctx, s, conn); err != nil {
		return err
	}
	return errCredentialRefused
}

func forgetConnectorCredential(ctx context.Context, s *Server, conn connectorRow) error {
	if conn.repository == "" {
		return nil
	}
	broker, err := connectorBroker(ctx, s)
	if err != nil {
		return err
	}
	err = broker.ForgetConnectorCredential(ctx, connectorBinding(conn))
	if err != nil && herrors.CodeOf(err) != herrors.CodeNotFound {
		return fmt.Errorf("forget connector credential: %w", err)
	}
	return nil
}

func verifyConnectorCredential(ctx context.Context, s *Server, broker cv1.Client, review thv1.ConnectorReview, check cv1.SettleConnectorFormReq) (cv1.ConnectorFormState, error) {
	client, err := connectorEgress(ctx, s)
	if err != nil {
		return cv1.ConnectorFormState{}, err
	}
	result := review.Recipe.VerifyCredential(ctx, client, check.Binding, check.Revision)
	if _, err := reviewRights(ctx, s, check.Binding.Owner, check.Binding.Space, &review); err != nil {
		return cv1.ConnectorFormState{}, err
	}
	state, err := broker.SettleConnectorForm(ctx, result)
	if err != nil {
		return state, fmt.Errorf("settle connector credential verification: %w", err)
	}
	return state, nil
}

func sendConnectorForm(ctx context.Context, s *Server, a ownerreq.ApprovedAction, conn connectorRow, review thv1.ConnectorReview) error {
	channel, err := requestChannel(s, ctx)
	if err != nil {
		return err
	}
	key := "channel.credential-form"
	recipe := review.Recipe
	if recipe.OAuth() != nil {
		key = "channel.connector-oauth-form"
	}
	b := connectorBinding(conn)
	if file := recipe.Launch.File; file != nil {
		egress, err := connectorEgress(ctx, s)
		if err != nil {
			return err
		}
		if _, err := egress.FileExec(ctx, ev1.FileExecReq{Command: *file, Binding: b, Preflight: true}, b.Request+"-preflight"); err != nil {
			return fmt.Errorf("preflight trusted credential delivery: %w", err)
		}
	}
	definition := thv1.CredentialFormDefinition(recipe, review.FormGroups)
	definition.Screens = review.FormScreens
	if definition.AccountProof {
		definition.PriorAccount = review.Rotates
	}
	_, err = channel.DeliverRequest(ctx, channelv1.DeliverRequestReq{
		Request: channelv1.CredentialFormPrefix + b.Request, Owner: a.Owner, Kind: channelv1.CredentialFormKind,
		Prompt: locale.T(locale.FromCode(a.Language), key), Deadline: a.AcceptedAt.Add(credentialFormTTL).Unix(),
		Conversation: a.Conversation, Form: &b, OAuth: recipe.OAuth(), FormPlan: thv1.CredentialPlan(recipe, conn.id),
		FormDefinition: definition,
	})
	if err != nil {
		return fmt.Errorf("deliver connector credential form: %w", err)
	}
	return ownerreq.ErrAwaitingExternalInput
}

func closeConnectorForm(ctx context.Context, s *Server, request string) error {
	channel, err := requestChannel(s, ctx)
	if err != nil {
		return err
	}
	_, err = channel.RetractRequest(ctx, channelv1.RetractRequestReq{Request: channelv1.CredentialFormPrefix + request})
	if err != nil && herrors.CodeOf(err) != herrors.CodeNotFound {
		return fmt.Errorf("close connector credential form: %w", err)
	}
	return nil
}

func cleanupCredentialApproval(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review thv1.ConnectorReview) error {
	conn := connectorRow{request: a.Request, owner: a.Owner, space: a.Space, key: review.Recipe.Ref(),
		repository: review.Scope(), fields: strings.Join(review.Recipe.CredentialFieldIDs(), ",")}
	err := s.db.QueryRowContext(ctx, "SELECT credential_fields FROM connectors WHERE request_id=$1", a.Request).Scan(&conn.fields)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read failed credential binding: %w", err)
	}
	return closeConnectorSecret(ctx, s, conn)
}
