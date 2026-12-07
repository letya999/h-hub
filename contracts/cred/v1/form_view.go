package v1

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
)

const FormKeyContext = "h-hub credential form v1"

// FormField comes from the approved recipe, never from the presentation.
type FormField struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Label      FormText `json:"label,omitzero"`
	Help       FormText `json:"help,omitzero"`
	Required   bool     `json:"required"`
	Sensitive  bool     `json:"sensitive"`
	Max        int      `json:"max"`
	Mode       string   `json:"mode,omitempty"`
	SourceRule string   `json:"source_rule,omitempty"`
	Provenance string   `json:"provenance,omitempty"`
}

type FormDefinition struct {
	AccountProof  bool   `json:",omitempty"`
	PriorAccount  string `json:",omitempty"`
	Fields        []FormField
	Groups        [][]string    `json:",omitempty"`
	Screens       []FormScreen  `json:",omitempty"`
	Methods       []string      `json:",omitempty"`
	Recipient     FormRecipient `json:",omitzero"`
	CollectOrigin bool          `json:",omitempty"`
	SetupOrigin   string        `json:",omitempty"`
	OriginSuffix  string        `json:",omitempty"`
}

type FormRecipient struct {
	Authority, Provider string
	Confirm             bool
}

func (r FormRecipient) Valid(destination string) bool {
	if r == (FormRecipient{}) {
		return true
	}
	if r.Authority == "" || r.Authority != RecipientAuthority(destination) {
		return false
	}
	if r.Provider == "" {
		return r.Confirm
	}
	return ValidProviderLabel(r.Provider)
}

func (r FormRecipient) AllowsSubmission(confirmed bool) bool {
	return !r.Confirm || confirmed
}

type ConnectorFormView struct {
	FormDefinition
	Destination, Operation string
	OAuth                  bool
	DeviceAvailable        bool     `json:",omitempty"`
	Rights                 []string `json:",omitempty"`
	AccountLabel           string   `json:",omitempty"`
	PairingCode            string   `json:",omitempty"`
	PublicKey, Context     []byte
	Snapshot               FormSnapshot
}

type FormSnapshot struct {
	Step, State string
	ExpiresAt   int64
	PollAfterMS int
	Device      *DevicePrompt             `json:",omitempty"`
	Reason      string                    `json:",omitempty"`
	Revision    int64                     `json:",omitempty"`
	Needed      string                    `json:",omitempty"`
	Received    []string                  `json:",omitempty"`
	Activation  string                    `json:",omitempty"`
	Actions     []string                  `json:",omitempty"`
	Attempt     *ConnectorAttemptProgress `json:",omitempty"`
}

func (f FormDefinition) Valid(binding ConnectorBinding, oauth bool) bool {
	if f.CollectOrigin {
		return !oauth && f.validOriginForm(binding) && f.ValidScreens(false)
	}
	if !f.validPriorAccount(binding.Request) {
		return false
	}
	if oauth {
		return f.validOAuthForm()
	}
	if len(f.Methods) != 0 {
		return false
	}
	names := make([]string, 0, len(f.Fields))
	for _, field := range f.Fields {
		if !field.valid() {
			return false
		}
		names = append(names, field.ID)
	}
	slices.Sort(names)
	return slices.Equal(names, ConnectorFields(binding.Fields)) && f.ValidScreens(false)
}

func (f FormDefinition) validOAuthForm() bool {
	return len(f.Fields) == 0 && len(f.Groups) == 0 && f.ValidScreens(true) &&
		(len(f.Methods) == 0 || slices.Equal(f.Methods, []string{"authorization-code"}) ||
			slices.Equal(f.Methods, []string{"authorization-code", "device"}))
}

func (f FormDefinition) validOriginForm(binding ConnectorBinding) bool {
	if binding.Fields != FormOriginField || len(f.Fields) != 1 || f.AccountProof || f.PriorAccount != "" ||
		f.Recipient != (FormRecipient{}) || len(f.Methods) != 0 {
		return false
	}
	field := f.Fields[0]
	return field.valid() && field.ID == FormOriginField && !field.Sensitive && field.Kind == "text" && field.Required
}

func (f FormDefinition) validPriorAccount(request string) bool {
	return f.PriorAccount == "" || f.AccountProof && ValidConnectorRequest(f.PriorAccount) && f.PriorAccount != request
}

func (f FormField) valid() bool {
	return connectorField.MatchString(f.ID) && f.Max > 0 && f.Max <= 32768 &&
		slices.Contains([]string{"text", "json", "bytes"}, f.Kind) &&
		slices.Contains([]string{"", "required", "optional", "probe"}, f.Mode) &&
		slices.Contains([]string{"", "required", "optional"}, f.SourceRule) && len(f.Provenance) <= 240 &&
		ValidFormText(f.Label, f.Help)
}

func (f FormDefinition) ValidGroups() bool {
	ids := make([]string, 0, len(f.Fields))
	for _, group := range f.Groups {
		if len(group) == 0 || len(group) > len(f.Fields) {
			return false
		}
		ids = append(ids, group...)
	}
	expected := make([]string, 0, len(f.Fields))
	for _, field := range f.Fields {
		expected = append(expected, field.ID)
	}
	slices.Sort(ids)
	slices.Sort(expected)
	return slices.Equal(ids, expected)
}

func FormSubmissionContext(b ConnectorBinding, p ConnectorBindingPlan, f FormDefinition) ([]byte, error) {
	raw, err := json.Marshal(struct {
		Action        string
		Binding       ConnectorBinding
		Plan          ConnectorBindingPlan
		Fields        []FormField
		Recipient     FormRecipient `json:",omitzero"`
		CollectOrigin bool          `json:",omitempty"`
		OriginSuffix  string        `json:",omitempty"`
	}{"submit", b, p, f.Fields, f.Recipient, f.CollectOrigin, f.OriginSuffix})
	if err != nil {
		return nil, fmt.Errorf("encode form context: %w", err)
	}
	hash := sha256.Sum256(raw)
	return hash[:], nil
}

func FormAttemptContext(b ConnectorBinding, p ConnectorBindingPlan, f FormDefinition, revision int64) ([]byte, error) {
	base, err := FormSubmissionContext(b, p, f)
	if err != nil || revision == 0 {
		return base, err
	}
	hash := sha256.Sum256(strconv.AppendInt(base, revision, 10))
	return hash[:], nil
}

func (c Client) ConnectorFormView(ctx context.Context, r SubmitConnectorFormReq) (ConnectorFormView, error) {
	return call(ctx, c.T, "ConnectorFormView", r, &ConnectorFormView{})
}
