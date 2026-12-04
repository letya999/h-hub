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
	case "pairing":
		return deliverCredentialForm(ctx, s, thv1.BrowserConfirmationDelivery(binding, state.Pairing, a.Conversation, locale.FromCode(a.Language)))
	case "pair-blocked":
		return offerFreshCredentialForm(ctx, s, a, conn, review.Passport)
	case "unpaired", "open":
		return sendConnectorForm(ctx, s, a, conn, review)
	case "ready":
		return nil
	}
	if err := closeConnectorSecret(ctx, s, conn); err != nil {
		return err
	}
	return errCredentialRefused
}

func deliverCredentialForm(ctx context.Context, s *Server, delivery channelv1.DeliverRequestReq) error {
	if delivery.Request == "" {
		return herrors.New(herrors.CodeConflict, "err.stale")
	}
	client, err := requestChannel(s, ctx)
	if err != nil {
		return err
	}
	if _, err := client.DeliverRequest(ctx, delivery); err != nil {
		return fmt.Errorf("deliver credential prompt: %w", err)
	}
	return ownerreq.ErrAwaitingExternalInput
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
	b := connectorBinding(conn)
	if file := review.Recipe.Launch.File; file != nil {
		egress, err := connectorEgress(ctx, s)
		if err != nil {
			return err
		}
		if _, err := egress.FileExec(ctx, ev1.FileExecReq{Command: *file, Binding: b, Preflight: true}, b.Request+"-preflight"); err != nil {
			return fmt.Errorf("preflight trusted credential delivery: %w", err)
		}
	}
	return deliverCredentialForm(ctx, s, review.FormDelivery(b, conn.id, a.Conversation, s.deps.Now().Add(credentialFormTTL).Unix(), locale.FromCode(a.Language)))
}

func closeConnectorSecret(ctx context.Context, s *Server, conn connectorRow) error {
	if conn.repository == "" {
		return nil
	}
	broker, err := connectorBroker(ctx, s)
	if err != nil {
		return err
	}
	if err := broker.ForgetConnectorCredential(ctx, connectorBinding(conn)); err != nil && herrors.CodeOf(err) != herrors.CodeNotFound {
		return fmt.Errorf("forget connector credential: %w", err)
	}
	channel, err := requestChannel(s, ctx)
	if err != nil {
		return err
	}
	_, err = channel.RetractRequest(ctx, channelv1.RetractRequestReq{Request: channelv1.CredentialFormPrefix + conn.request})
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
