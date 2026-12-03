package v1

import (
	"context"
	"fmt"

	"github.com/letya999/h-hub/shared/httpapi"
)

const (
	ConnectorSucceeded = "succeeded"
	ConnectorRejected  = "rejected"
	ConnectorUncertain = "uncertain"
)

type ConnectorOutcomeReq struct {
	Decision, Result string
}

func ConnectorOutcomeOp(observe func(context.Context, ConnectorOutcomeReq) (RevokeResp, error)) httpapi.Handler {
	return op(observe)
}

func (c Client) ObserveConnectorUse(ctx context.Context, r ConnectorOutcomeReq) error {
	var out RevokeResp
	if err := c.T.Call(ctx, "ObserveConnectorUse", r, &out); err != nil {
		return fmt.Errorf("record connector use outcome: %w", err)
	}
	return nil
}
