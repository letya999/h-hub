package svc

import (
	"cmp"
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

var errCredentialRefused = errors.New("connector credential was refused or expired")

func beginReviewedConnector(ctx context.Context, s *Server, c toolCall, review thv1.ConnectorReview) (thv1.BeginConnectorResult, error) {
	var out thv1.BeginConnectorResult
	if _, err := reviewRights(ctx, s, c.claims.Owner, c.claims.Space, &review); err != nil {
		return out, err
	}
	current, err := connectorSlot(ctx, s.db, c.claims.Owner, c.claims.Space, review.Target)
	if err == nil {
		if current.key == review.Recipe.Ref() && current.state == "live" &&
			(current.credentialScope == review.Scope() || thv1.OriginPending(review.Recipe)) {
			return thv1.BeginConnectorResult{ID: current.id, State: "live", Inventory: current.inventory}, nil
		}
		return out, herrors.New(herrors.CodeConflict, "err.machine-state")
	}
	if herrors.CodeOf(err) != herrors.CodeNotFound {
		return out, err
	}
	return requestExternalReview(ctx, s, c, review)
}

func awaitConnectorOrigin(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review thv1.ConnectorReview) (string, error) {
	conn, err := connectorSlot(ctx, s.db, a.Owner, a.Space, review.Target)
	if err == nil {
		draft, err := thv1.DecodeRecipe(conn.draft)
		if err != nil || conn.request != cmp.Or(review.Prior, a.Request) || !thv1.OriginBound(draft) || draft.Access() == nil {
			return "", herrors.ErrStale
		}
		return draft.Access().Destination.Origin, nil
	}
	if herrors.CodeOf(err) != herrors.CodeNotFound {
		return "", err
	}
	b := cv1.ConnectorBinding{Request: a.Request + "-origin", Owner: a.Owner, Space: a.Space,
		Recipe: review.Recipe.Ref(), Fields: cv1.FormOriginField}
	state, err := connectorOriginState(ctx, s, b)
	if err != nil {
		return "", err
	}
	switch state.State {
	case "pending":
		return state.SetupOrigin, nil
	case "pairing":
		return "", deliverCredentialForm(ctx, s, thv1.BrowserConfirmationDelivery(b, state.Pairing, a.Conversation, locale.FromCode(a.Language)))
	case "expired", "rejected":
		return "", errCredentialRefused
	default:
		return "", deliverCredentialForm(ctx, s, connectorOriginForm(a, b, s.deps.Now(), review.Recipe.Network.Origin.Suffix))
	}
}

func connectorOriginState(ctx context.Context, s *Server, b cv1.ConnectorBinding) (cv1.ConnectorFormState, error) {
	broker, err := connectorBroker(ctx, s)
	if err != nil {
		return cv1.ConnectorFormState{}, err
	}
	state, err := broker.ConnectorFormState(ctx, b)
	if herrors.CodeOf(err) == herrors.CodeNotFound {
		return cv1.ConnectorFormState{State: "open"}, nil
	}
	return state, err //nolint:wrapcheck // preserve the broker's refusal
}

func connectorOriginForm(a ownerreq.ApprovedAction, b cv1.ConnectorBinding, now time.Time, suffix string) channelv1.DeliverRequestReq {
	field := cv1.FormField{ID: cv1.FormOriginField, Kind: "text", Required: true, Max: 1024,
		Label: cv1.FormText{EN: locale.T(locale.EN, "form.recipient"), RU: locale.T(locale.RU, "form.recipient")}}
	return channelv1.DeliverRequestReq{Request: channelv1.CredentialFormPrefix + b.Request,
		Owner: a.Owner, Kind: channelv1.CredentialFormKind, Conversation: a.Conversation,
		Deadline: min(a.Deadline.Unix(), now.Add(10*time.Minute).Unix()), Form: &b,
		Prompt:         locale.T(locale.FromCode(a.Language), "form.recipient"),
		FormDefinition: cv1.FormDefinition{Fields: []cv1.FormField{field}, CollectOrigin: true, OriginSuffix: suffix}}
}

func connectorBinding(conn connectorRow) cv1.ConnectorBinding {
	return thv1.PinConnectorBinding(cv1.ConnectorBinding{Request: conn.request, Owner: conn.owner, Space: conn.space,
		Recipe: conn.key, Scope: conn.credentialScope, Fields: conn.fields}, conn.id, conn.target, conn.draft)
}

func connectorBroker(ctx context.Context, s *Server) (cv1.Client, error) {
	token, err := s.toks.Token(ctx, "credential-broker")
	if err != nil {
		return cv1.Client{}, fmt.Errorf("connector broker token: %w", err)
	}
	wire := s.deps.Peer.Client(s.deps.BrokerURL, "credential-broker", token, 5*time.Second)
	return cv1.Client{T: cv1.HTTP{C: wire}}, nil
}

func awaitConnectorCredential(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review thv1.ConnectorReview, conn *connectorRow) error {
	binding := connectorBinding(*conn)
	state, err := connectorCredentialState(ctx, s, review, binding, &conn.attempt)
	if err != nil {
		return err
	}
	switch state.State {
	case "pending", cv1.FormAwaitingDecision:
		return ownerreq.ErrAwaitingExternalInput
	case "pairing":
		return deliverCredentialForm(ctx, s, thv1.BrowserConfirmationDelivery(binding, state.Pairing, a.Conversation, locale.FromCode(a.Language)))
	case "pair-blocked":
		return offerFreshCredentialForm(ctx, s, a, *conn, review.Passport)
	case "unpaired", "open":
		return sendConnectorForm(ctx, s, a, *conn, review)
	case "ready":
		if state.AccountReview != nil {
			return deliverCredentialForm(ctx, s, thv1.FirstAccountDelivery(binding, state.AccountReview, a.Conversation, locale.FromCode(a.Language)))
		}
		return nil
	}
	if err := closeConnectorSecret(ctx, s, *conn); err != nil {
		return err
	}
	return errCredentialRefused
}

func deliverCredentialForm(ctx context.Context, s *Server, delivery channelv1.DeliverRequestReq) error {
	client, err := requestChannel(s, ctx)
	if err != nil {
		return err
	}
	if _, err := client.DeliverRequest(ctx, delivery); err != nil {
		return fmt.Errorf("deliver credential prompt: %w", err)
	}
	if delivery.Kind == channelv1.FirstAccountReviewKind {
		return nil
	}
	return ownerreq.ErrAwaitingExternalInput
}

func connectorCredentialState(ctx context.Context, s *Server, review thv1.ConnectorReview, binding cv1.ConnectorBinding, attempt *connectorAttempt) (cv1.ConnectorFormState, error) {
	broker, err := connectorBroker(ctx, s)
	if err != nil {
		return cv1.ConnectorFormState{}, err
	}
	state, err := broker.ConnectorFormState(ctx, binding)
	if herrors.CodeOf(err) == herrors.CodeNotFound {
		state.State, err = "open", nil
	}
	if err != nil {
		return state, fmt.Errorf("get connector credential state: %w", err)
	}
	if err := checkpointCredentialAttempt(ctx, s, attempt, state.State); err != nil {
		return state, err
	}
	if state.State != "pending" {
		return state, nil
	}
	client, err := connectorEgress(ctx, s)
	if err != nil {
		return cv1.ConnectorFormState{}, err
	}
	result := review.Recipe.VerifyCredential(ctx, client, binding, state.Revision)
	if _, err := reviewRights(ctx, s, binding.Owner, binding.Space, &review); err != nil {
		return cv1.ConnectorFormState{}, err
	}
	if state, err = broker.SettleConnectorForm(ctx, result); err != nil {
		return state, fmt.Errorf("settle connector credential verification: %w", err)
	}
	return state, checkpointCredentialAttempt(ctx, s, attempt, state.State)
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
	deadline := conn.attempt.deadline.Unix()
	return deliverCredentialForm(ctx, s, review.FormDelivery(b, conn.id, a.Conversation, deadline, locale.FromCode(a.Language)))
}

func closeConnectorSecret(ctx context.Context, s *Server, conn connectorRow) error {
	if conn.credentialScope == "" {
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
	if _, err := channel.RetractRequest(ctx, channelv1.RetractRequestReq{Request: channelv1.CredentialFormPrefix + conn.request}); err != nil && herrors.CodeOf(err) != herrors.CodeNotFound {
		return fmt.Errorf("close connector credential form: %w", err)
	}
	return nil
}

func cleanupCredentialApproval(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review thv1.ConnectorReview) error {
	conn := connectorRow{request: a.Request, owner: a.Owner, space: a.Space, key: review.Recipe.Ref(),
		credentialScope: review.Scope(), fields: strings.Join(review.Recipe.CredentialFieldIDs(), ",")}
	if err := s.db.QueryRowContext(ctx, "SELECT credential_fields FROM connectors WHERE request_id=$1", a.Request).Scan(&conn.fields); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read failed credential binding: %w", err)
	}
	return closeConnectorSecret(ctx, s, conn)
}
