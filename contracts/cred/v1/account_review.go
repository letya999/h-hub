package v1

import (
	"context"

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
	_, err := call(ctx, c.T, "RejectConnectorAccount", r, &ConnectorFormState{})
	return err
}
