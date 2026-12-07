package svc

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	credv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func validPairingPrompt(r cv1.DeliverRequestReq) bool {
	return r.AccountReview == nil && r.Pairing != nil && r.Pairing.Valid() &&
		matchesCredentialPrompt(r, cv1.BrowserPairingPrefix+r.Pairing.ID, r.Pairing.ExpiresAt, 2)
}

func validFirstAccountPrompt(r cv1.DeliverRequestReq) bool {
	return r.Pairing == nil && r.AccountReview != nil && r.AccountReview.Valid() &&
		matchesCredentialPrompt(r, cv1.FirstAccountReviewPrefix+r.AccountReview.ID, r.AccountReview.ExpiresAt, 1)
}

func matchesCredentialPrompt(r cv1.DeliverRequestReq, request string, expires int64, options int) bool {
	return validFormAddressee(r) && r.OAuth == nil && r.Deadline == expires && r.Request == request && len(r.Options) == options
}

func credentialChatUser(r inputRow, l linkRow, space string) bool {
	user, err := strconv.ParseInt(r.external, 10, 64)
	return err == nil && user > 0 && l.open && space == l.credentialSpace && r.channel == "telegram" &&
		r.kind == "answer" && r.external == r.chat && r.topic == ""
}

func (o *requestOps) answerCredentialPrompt(ctx context.Context, r inputRow, l linkRow, space string, choice int) error {
	if !credentialChatUser(r, l, space) {
		return o.refuseClosed(ctx, r, l.language(r))
	}
	principal, err := credentialPrincipal(ctx, o.db, r, l)
	if err != nil {
		return err
	}
	if !principal.Valid() {
		return o.refuseClosed(ctx, r, l.language(r))
	}
	broker, err := o.brokerClient(ctx, o.deps.BrokerPeer)
	if err != nil {
		return err
	}
	key, err := applyCredentialChatDecision(ctx, broker, l, principal, choice)
	if herrors.CodeOf(err) == herrors.CodeForbidden || herrors.CodeOf(err) == herrors.CodeConflict {
		return o.refuseClosed(ctx, r, l.language(r))
	}
	if err != nil {
		return fmt.Errorf("apply credential chat decision: %w", err)
	}
	return o.completeAnswer(ctx, r, l, key)
}

func applyCredentialChatDecision(ctx context.Context, broker *credv1.Client, l linkRow, principal credv1.Principal, choice int) (string, error) {
	if id, ok := strings.CutPrefix(l.request, cv1.FirstAccountReviewPrefix); ok && choice == 1 {
		if err := broker.RejectConnectorAccount(ctx, credv1.RejectConnectorAccountReq{
			Request: l.credentialRequest, Owner: l.owner, Space: l.credentialSpace, Principal: principal, Review: id,
		}); err != nil {
			return "", fmt.Errorf("reject account from private chat: %w", err)
		}
		return "form.account-rejected", nil
	}
	id, ok := strings.CutPrefix(l.request, cv1.BrowserPairingPrefix)
	if !ok || choice < 1 || choice > 2 {
		return "", herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if _, err := broker.DecideConnectorBrowser(ctx, credv1.BrowserPairDecision{
		Request: l.credentialRequest, Owner: l.owner, Space: l.credentialSpace, Principal: principal, Confirm: choice == 1,
		Pairing: credv1.BrowserPairing{ID: id, ExpiresAt: l.deadline},
	}); err != nil {
		return "", fmt.Errorf("confirm or refuse browser from private chat: %w", err)
	}
	if choice == 2 {
		return "channel.request-denied", nil
	}
	return "channel.request-accepted", nil
}
