package v1

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

const CredentialAccountPrefix = "cred://account/"

type CredentialAccountChoice struct {
	Ref, Label string
}

type ConnectorFormAccounts struct {
	Accounts []CredentialAccountChoice
}

func (c Client) ConnectorFormAccounts(ctx context.Context, r SubmitConnectorFormReq) (ConnectorFormAccounts, error) {
	var out ConnectorFormAccounts
	if err := c.T.Call(ctx, "ConnectorFormAccounts", r, &out); err != nil {
		return out, fmt.Errorf("list paired credential accounts: %w", err)
	}
	return out, nil
}

// ConnectorBindingPlan is the approved use, including the account compatibility key.
type ConnectorBindingPlan struct {
	Connector, Digest, Requirement string
	Provider, Purpose              string
	Destination, Operation         string
	Consumer                       string
}

var credentialDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)
var credentialAccount = regexp.MustCompile(`^account-[a-zA-Z0-9]{16,64}$`)

func (p ConnectorBindingPlan) Valid() bool {
	return ValidConnectorRequest(p.Connector) && credentialDigest.MatchString(p.Digest) &&
		connectorField.MatchString(p.Requirement) && credentialDigest.MatchString(p.Purpose) &&
		validPlanText(p.Provider) && validPlanText(p.Destination) && validPlanText(p.Operation) &&
		p.Consumer == "egress-gateway"
}

func validPlanText(value string) bool {
	return len(value) > 0 && len(value) <= 512 && !strings.ContainsAny(value, "\r\n\x00")
}

func ConnectorAccountID(ref string) string {
	id, ok := strings.CutPrefix(ref, CredentialAccountPrefix)
	if !ok || !credentialAccount.MatchString(id) {
		return ""
	}
	return id
}
