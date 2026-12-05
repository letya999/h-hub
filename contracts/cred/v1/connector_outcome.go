package v1

import (
	"context"
	"fmt"

	"github.com/letya999/h-hub/shared/httpapi"
)

type ConnectorOutcome string

const (
	ConnectorSucceeded          ConnectorOutcome = "succeeded"
	ConnectorAuthenticated      ConnectorOutcome = "authenticated"
	ConnectorConfirmed          ConnectorOutcome = "confirmed"
	ConnectorRejected           ConnectorOutcome = "rejected"
	ConnectorUncertain          ConnectorOutcome = "uncertain"
	ConnectorUnavailable        ConnectorOutcome = "unavailable"
	ConnectorReviewRequired     ConnectorOutcome = "review-required"
	ConnectorNeedsField         ConnectorOutcome = "needs-field"
	ConnectorInsufficientRights ConnectorOutcome = "insufficient-rights"
)

func (o ConnectorOutcome) IsVerification() bool {
	switch o {
	case ConnectorAuthenticated, ConnectorConfirmed, ConnectorRejected, ConnectorUncertain, ConnectorUnavailable,
		ConnectorReviewRequired, ConnectorNeedsField, ConnectorInsufficientRights:
		return true
	default:
		return false
	}
}

type ConnectorOutcomeReq struct {
	Decision string
	Result   ConnectorOutcome
}

func ConnectorSettlementOp(observe func(context.Context, ConnectorOutcomeReq) (RevokeResp, error)) httpapi.Handler {
	return op(observe)
}

func (c Client) SettleConnectorUse(ctx context.Context, r ConnectorOutcomeReq) error {
	var out RevokeResp
	if err := c.T.Call(ctx, "ObserveConnectorUse", r, &out); err != nil {
		return fmt.Errorf("record connector use outcome: %w", err)
	}
	return nil
}
