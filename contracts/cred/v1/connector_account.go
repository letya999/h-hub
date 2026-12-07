package v1

import (
	"context"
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
	return call(ctx, c.T, "ConnectorFormAccounts", r, &ConnectorFormAccounts{})
}

// ConnectorBindingPlan is the approved use, including the account compatibility key.
type ConnectorBindingPlan struct {
	Connector, Target, Digest, Requirement string
	Provider, Purpose                      string
	Destination, Operation                 string
	Consumer                               string
	WorkerPin, Capabilities                string `json:",omitempty"`
}

type ConnectorPin struct {
	Connector, Digest, Requirement string
}

func (p ConnectorBindingPlan) Pin() ConnectorPin {
	return ConnectorPin{p.Connector, p.Digest, p.Requirement}
}

func (p ConnectorBindingPlan) Authorizes(req AcquireConnectorReq) bool {
	return p.Valid() && p.Pin() == req.Binding.Pin && p.Destination == req.Destination && p.Operation == req.Operation &&
		len(req.Route) <= 512 && !strings.ContainsAny(req.Route, "\r\n\x00")
}

// EqualIntake compares the original paired request, including migrated rows.
func (b ConnectorBinding) EqualIntake(other ConnectorBinding) bool {
	b.Pin, other.Pin = ConnectorPin{}, ConnectorPin{}
	b.Capability, other.Capability = "", ""
	return b == other
}

var connectorTarget = regexp.MustCompile(`^[a-z0-9-]+$`)
var credentialDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)
var credentialAccount = regexp.MustCompile(`^account-[a-zA-Z0-9]{16,64}$`)

func (p ConnectorBindingPlan) Valid() bool {
	return ValidConnectorRequest(p.Connector) && connectorTarget.MatchString(p.Target) && credentialDigest.MatchString(p.Digest) &&
		connectorField.MatchString(p.Requirement) && credentialDigest.MatchString(p.Purpose) &&
		validPlanText(p.Provider) && validPlanText(p.Destination) && validPlanText(p.Operation) &&
		p.Consumer == "egress-gateway" && len(p.Capabilities) <= 1024 &&
		(p.WorkerPin == "" || credentialDigest.MatchString(p.WorkerPin))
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
