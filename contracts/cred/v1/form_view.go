package v1

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
)

const FormKeyContext = "h-hub credential form v1"

// FormField comes from the approved recipe, never from the presentation.
type FormField struct {
	ID, Kind, LabelKey  string
	Required, Sensitive bool
	Max                 int
}

type FormDefinition struct {
	Fields []FormField
	Groups [][]string `json:",omitempty"`
}

type ConnectorFormView struct {
	FormDefinition
	Destination, Operation string
	OAuth                  bool
	PublicKey, Context     []byte
}

func (f FormDefinition) Valid(binding ConnectorBinding, oauth bool) bool {
	if oauth {
		return len(f.Fields) == 0 && len(f.Groups) == 0
	}
	names := make([]string, 0, len(f.Fields))
	for _, field := range f.Fields {
		if !field.valid() {
			return false
		}
		names = append(names, field.ID)
	}
	slices.Sort(names)
	return slices.Equal(names, ConnectorFields(binding.Fields))
}

func (f FormField) valid() bool {
	return connectorField.MatchString(f.ID) && f.Max > 0 && f.Max <= 32768 &&
		(f.Kind == "text" || f.Kind == "json" || f.Kind == "bytes") &&
		(f.LabelKey == "form.credential.field" || f.LabelKey == "form.token")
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
		Action  string
		Binding ConnectorBinding
		Plan    ConnectorBindingPlan
		Fields  []FormField
	}{"submit", b, p, f.Fields})
	if err != nil {
		return nil, fmt.Errorf("encode form context: %w", err)
	}
	hash := sha256.Sum256(raw)
	return hash[:], nil
}

func (c Client) ConnectorFormView(ctx context.Context, r SubmitConnectorFormReq) (ConnectorFormView, error) {
	var out ConnectorFormView
	if err := c.T.Call(ctx, "ConnectorFormView", r, &out); err != nil {
		return out, fmt.Errorf("read paired credential form: %w", err)
	}
	return out, nil
}
