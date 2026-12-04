package v1

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"

	"github.com/letya999/h-hub/shared/httpapi"
)

// BrowserPairing identifies one pending comparison. Its code grants no access.
type BrowserPairing struct {
	ID        string
	ExpiresAt int64
}

func (p BrowserPairing) Valid() bool {
	return validIntakeChallenge(p.ID) && p.ExpiresAt > 0
}

func validIntakeChallenge(id string) bool {
	b, err := base64.RawURLEncoding.Strict().DecodeString(id)
	return err == nil && len(b) == 16
}

func (p BrowserPairing) Code() string {
	sum := sha256.Sum256([]byte("connector browser comparison v1\x00" + p.ID))
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(sum[:4])%1000000)
}

type BrowserPairDecision struct {
	Request, Owner, Space string
	Pairing               BrowserPairing
	Principal             Principal
	Confirm               bool
}

func BrowserPairDecisionOp(apply func(context.Context, BrowserPairDecision) (ConnectorFormState, error)) httpapi.Handler {
	return op(apply)
}

func (c Client) DecideConnectorBrowser(ctx context.Context, r BrowserPairDecision) (ConnectorFormState, error) {
	var out ConnectorFormState
	if err := c.T.Call(ctx, "DecideConnectorBrowser", r, &out); err != nil {
		return out, fmt.Errorf("decide connector browser: %w", err)
	}
	return out, nil
}
