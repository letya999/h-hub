package v1

import (
	"context"
	"fmt"

	"github.com/letya999/h-hub/shared/httpapi"
)

type FirstAccountReview struct {
	ID, Label string
	ExpiresAt int64
}

func (r FirstAccountReview) Valid() bool {
	return validIntakeChallenge(r.ID) && ValidProviderLabel(r.Label) && r.ExpiresAt > 0
}

type RejectConnectorAccountReq struct {
	Request, Owner, Space, Review string
	Principal                     Principal
}

func RejectConnectorAccountOp(apply func(context.Context, RejectConnectorAccountReq) (ConnectorFormState, error)) httpapi.Handler {
	return op(apply)
}

func (c Client) RejectConnectorAccount(ctx context.Context, r RejectConnectorAccountReq) error {
	if err := c.T.Call(ctx, "RejectConnectorAccount", r, &ConnectorFormState{}); err != nil {
		return fmt.Errorf("reject first connector account: %w", err)
	}
	return nil
}
