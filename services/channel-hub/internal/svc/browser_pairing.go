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
	return validFormAddressee(r) && r.Pairing != nil && r.Pairing.Valid() &&
		r.OAuth == nil && r.Deadline == r.Pairing.ExpiresAt && r.Request == cv1.BrowserPairingPrefix+r.Pairing.ID && len(r.Options) == 2
}

func browserPairDecision(r inputRow, l linkRow, space string, choice int) (credv1.BrowserPairDecision, bool) {
	var out credv1.BrowserPairDecision
	user, err := strconv.ParseInt(r.external, 10, 64)
	if err != nil || user <= 0 || !l.open || space != l.browserSpace || r.channel != "telegram" ||
		r.kind != "answer" || r.external != r.chat || r.topic != "" || choice < 1 || choice > 2 {
		return out, false
	}
	id, ok := strings.CutPrefix(l.request, cv1.BrowserPairingPrefix)
	return credv1.BrowserPairDecision{
		Request: l.browserRequest, Owner: l.owner, Space: l.browserSpace, UserID: user, Confirm: choice == 1,
		Pairing: credv1.BrowserPairing{ID: id, ExpiresAt: l.deadline},
	}, ok
}

func (o *requestOps) answerBrowserPairing(ctx context.Context, r inputRow, l linkRow, space string, choice int) error {
	decision, ok := browserPairDecision(r, l, space, choice)
	if !ok {
		return o.refuseClosed(ctx, r, l.language(r))
	}
	broker, err := o.brokerClient(ctx, o.deps.BrokerPeer)
	if err != nil {
		return err
	}
	_, err = broker.DecideConnectorBrowser(ctx, decision)
	if herrors.CodeOf(err) == herrors.CodeForbidden || herrors.CodeOf(err) == herrors.CodeConflict {
		return o.refuseClosed(ctx, r, l.language(r))
	}
	if err != nil {
		return fmt.Errorf("apply chat browser decision: %w", err)
	}
	if choice == 2 {
		return o.completeAnswer(ctx, r, l, "channel.request-denied")
	}
	return o.completeAnswer(ctx, r, l, "channel.request-accepted")
}
