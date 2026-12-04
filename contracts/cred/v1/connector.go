package v1

import (
	"context"
	"fmt"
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
	Verify                        bool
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
	retire func(context.Context, ConnectorBinding) (ConnectorFormState, error)) map[string]httpapi.Handler {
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
	}
}

func (c Client) OpenConnectorForm(ctx context.Context, r OpenConnectorFormReq) (OpenConnectorFormResp, error) {
	var out OpenConnectorFormResp
	if err := c.T.Call(ctx, "OpenConnectorForm", r, &out); err != nil {
		return out, fmt.Errorf("open connector form: %w", err)
	}
	return out, nil
}

func (c Client) SubmitConnectorForm(ctx context.Context, r SubmitConnectorFormReq) (ConnectorFormState, error) {
	var out ConnectorFormState
	if err := c.T.Call(ctx, "SubmitConnectorForm", r, &out); err != nil {
		return out, fmt.Errorf("submit connector form: %w", err)
	}
	return out, nil
}

func (c Client) ConnectorFormState(ctx context.Context, r ConnectorBinding) (ConnectorFormState, error) {
	var out ConnectorFormState
	if err := c.T.Call(ctx, "ConnectorFormState", r, &out); err != nil {
		return out, fmt.Errorf("read connector form state: %w", err)
	}
	return out, nil
}

func (c Client) SettleConnectorForm(ctx context.Context, r SettleConnectorFormReq) (ConnectorFormState, error) {
	var out ConnectorFormState
	if err := c.T.Call(ctx, "SettleConnectorForm", r, &out); err != nil {
		return out, fmt.Errorf("verify connector form: %w", err)
	}
	return out, nil
}

func (c Client) AcquireConnector(ctx context.Context, r AcquireConnectorReq) (AcquireResp, error) {
	var out AcquireResp
	if err := c.T.Call(ctx, "AcquireConnector", r, &out); err != nil {
		return out, fmt.Errorf("acquire connector credential: %w", err)
	}
	return out, nil
}

func (c Client) ForgetConnectorCredential(ctx context.Context, r ConnectorBinding) error {
	var out ConnectorFormState
	if err := c.T.Call(ctx, "ForgetConnectorCredential", r, &out); err != nil {
		return fmt.Errorf("forget connector credential: %w", err)
	}
	return nil
}

func (c Client) RetireConnectorForm(ctx context.Context, r ConnectorBinding) error {
	var out ConnectorFormState
	if err := c.T.Call(ctx, "RetireConnectorForm", r, &out); err != nil {
		return fmt.Errorf("retire connector form: %w", err)
	}
	return nil
}
