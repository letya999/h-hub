package v1

import (
	"context"
	"regexp"
	"strings"

	"github.com/letya999/h-hub/shared/httpapi"
)

// ConnectorBinding ties one credential to the approval used to create a target.
type ConnectorBinding struct {
	Request, Owner, Space, Recipe, Scope string
	Fields                               string
	Pin                                  ConnectorPin `json:",omitzero"`
	Capability                           string       `json:",omitempty"`
}

var connectorRequest = regexp.MustCompile(`^[a-zA-Z0-9-]{12,96}$`)
var connectorField = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)
var connectorPrincipal = regexp.MustCompile(`^cp-[a-f0-9]{32}$`)

type Principal string

func (p Principal) Valid() bool { return connectorPrincipal.MatchString(string(p)) }

func ValidConnectorRequest(s string) bool { return connectorRequest.MatchString(s) }

func (b ConnectorBinding) Valid() bool {
	return ValidConnectorRequest(b.Request) && b.Owner != "" && b.Space != "" &&
		len(b.Recipe) > 0 && len(b.Recipe) <= 512 &&
		(b.Fields != "" && ConnectorFields(b.Fields) != nil || b.Fields == "" && len(b.Scope) > 0 && len(b.Scope) <= 512)
}

// ConnectorFields parses the canonical, secret-free schema for a form.
func ConnectorFields(raw string) []string {
	if raw == "" {
		return []string{"value"}
	}
	fields := strings.Split(raw, ",")
	if len(fields) > 8 {
		return nil
	}
	previous := ""
	for _, field := range fields {
		if field <= previous || !connectorField.MatchString(field) {
			return nil
		}
		previous = field
	}
	return fields
}

type OpenConnectorFormReq struct {
	Binding    ConnectorBinding
	Plan       ConnectorBindingPlan `json:",omitzero"`
	Principal  Principal            `json:",omitempty"`
	ExpiresAt  int64
	Loopback   bool
	OAuth      *OAuthProfile  `json:",omitempty"`
	Callback   string         `json:",omitempty"`
	Definition FormDefinition `json:",omitzero"`
}

const FormAwaitingDecision = "awaiting-decision"
const FormOriginField = "origin"

type SubmitConnectorFormReq struct {
	Request            string `json:",omitempty"`
	BrowserTicket      string
	Loopback           bool   `json:",omitempty"`
	AccountRef         string `json:",omitempty"`
	ExternalRef        string `json:",omitempty"`
	Ciphertext         []byte `json:",omitempty"`
	BrowserSession     string `json:",omitempty"`
	BeginBrowser       bool   `json:",omitempty"`
	StatusOnly         bool   `json:",omitempty"`
	Cancel             bool   `json:",omitempty"`
	RetryIntake        bool   `json:",omitempty"`
	RetryLaunch        bool   `json:",omitempty"`
	ConfirmRecipient   bool   `json:",omitempty"`
	Revision           int64  `json:",omitempty"`
	ActivationRevision int64  `json:",omitempty"`
}

type OpenConnectorFormResp struct {
	State, BrowserTicket string
	ExpiresAt            int64
}

type ConnectorFormState struct {
	State         string
	Request       string                    `json:",omitempty"`
	Revision      int64                     `json:",omitempty"`
	SetupOrigin   string                    `json:",omitempty"`
	Pairing       *BrowserPairing           `json:",omitempty"`
	AccountReview *FirstAccountReview       `json:",omitempty"`
	Attempt       *ConnectorAttemptProgress `json:",omitempty"`
}

type SettleConnectorFormReq struct {
	Binding      ConnectorBinding
	Revision     int64 `json:",omitempty"`
	Outcome      ConnectorOutcome
	Field        string `json:",omitempty"`
	Account      string `json:",omitempty"`
	AccountLabel string `json:",omitempty"`
}

type AcquireConnectorReq struct {
	Binding                       ConnectorBinding
	Verify, InspectInventory      bool
	Destination, Operation, Route string
}

type ConnectorFormHandlers struct {
	Open     func(context.Context, OpenConnectorFormReq) (OpenConnectorFormResp, error)
	Accounts func(context.Context, SubmitConnectorFormReq) (ConnectorFormAccounts, error)
	Submit   func(context.Context, SubmitConnectorFormReq) (ConnectorFormState, error)
	State    func(context.Context, ConnectorBinding) (ConnectorFormState, error)
	Settle   func(context.Context, SettleConnectorFormReq) (ConnectorFormState, error)
	Forget   func(context.Context, ConnectorBinding) (ConnectorFormState, error)
	Acquire  func(context.Context, AcquireConnectorReq) (AcquireResp, error)
}

func ConnectorFormOps(h ConnectorFormHandlers, view func(context.Context, SubmitConnectorFormReq) (ConnectorFormView, error),
	retire func(context.Context, ConnectorBinding) (ConnectorFormState, error),
	seal func(context.Context, WorkerCredentialReq) (WorkerCredential, error)) map[string]httpapi.Handler {
	return map[string]httpapi.Handler{
		"OpenConnectorForm":         op(h.Open),
		"ConnectorFormView":         op(view),
		"ConnectorFormAccounts":     op(h.Accounts),
		"SubmitConnectorForm":       op(h.Submit),
		"ConnectorFormState":        op(h.State),
		"SettleConnectorForm":       op(h.Settle),
		"ForgetConnectorCredential": op(h.Forget),
		"RetireConnectorForm":       op(retire),
		"AcquireConnector":          op(h.Acquire),
		"SealWorkerCredential":      op(seal),
	}
}

func (c Client) OpenConnectorForm(ctx context.Context, r OpenConnectorFormReq) (OpenConnectorFormResp, error) {
	return call(ctx, c.T, "OpenConnectorForm", r, &OpenConnectorFormResp{})
}

func (c Client) SubmitConnectorForm(ctx context.Context, r SubmitConnectorFormReq) (ConnectorFormState, error) {
	return call(ctx, c.T, "SubmitConnectorForm", r, &ConnectorFormState{})
}

func (c Client) ConnectorFormState(ctx context.Context, r ConnectorBinding) (ConnectorFormState, error) {
	return call(ctx, c.T, "ConnectorFormState", r, &ConnectorFormState{})
}

func (c Client) SettleConnectorForm(ctx context.Context, r SettleConnectorFormReq) (ConnectorFormState, error) {
	return call(ctx, c.T, "SettleConnectorForm", r, &ConnectorFormState{})
}

func (c Client) AcquireConnector(ctx context.Context, r AcquireConnectorReq) (AcquireResp, error) {
	return call(ctx, c.T, "AcquireConnector", r, &AcquireResp{})
}

func (c Client) ForgetConnectorCredential(ctx context.Context, r ConnectorBinding) error {
	_, err := call(ctx, c.T, "ForgetConnectorCredential", r, &ConnectorFormState{})
	return err
}

func (c Client) RetireConnectorForm(ctx context.Context, r ConnectorBinding) error {
	_, err := call(ctx, c.T, "RetireConnectorForm", r, &ConnectorFormState{})
	return err
}
