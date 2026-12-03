package svc

import (
	"context"
	"crypto/ecdh"
	"crypto/hpke"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/seal"
)

const formKeyPurpose = "connector-form-hpke-key"

type formRecord struct {
	ticket, key []byte
	definition  string
}

func normalizedFormDefinition(r cv1.OpenConnectorFormReq) cv1.FormDefinition {
	definition := r.Definition
	if len(definition.Fields) == 0 && r.OAuth == nil && !r.Plan.Valid() {
		for _, id := range cv1.ConnectorFields(r.Binding.Fields) {
			definition.Fields = append(definition.Fields, cv1.FormField{
				ID: id, Kind: "text", Required: true, Sensitive: true, Max: 2048, LabelKey: "form.credential.field"})
		}
	}
	if !definition.ValidGroups() {
		definition.Groups = nil
	}
	return definition
}

func newFormRecord(sealer *seal.Seal, r cv1.OpenConnectorFormReq) (formRecord, error) {
	var out formRecord
	raw, err := json.Marshal(r.Definition)
	if err != nil {
		return out, fmt.Errorf("encode credential form: %w", err)
	}
	out.definition = string(raw)
	out.ticket, err = sealer.Seal(connectorTicketPurpose, r.Binding.Request, []byte(rand.Text()))
	if err != nil {
		return out, fmt.Errorf("seal form ticket: %w", err)
	}
	if r.OAuth != nil {
		return out, nil
	}
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return out, fmt.Errorf("generate form key: %w", err)
	}
	private := key.Bytes()
	defer clear(private)
	out.key, err = sealer.Seal(formKeyPurpose, r.Binding.Request, private)
	if err != nil {
		return out, fmt.Errorf("seal form key: %w", err)
	}
	return out, nil
}

func (s connectorFormOps) connectorFormView(ctx context.Context, r cv1.SubmitConnectorFormReq) (cv1.ConnectorFormView, error) {
	var out cv1.ConnectorFormView
	if len(r.Ciphertext) != 0 || r.AccountRef != "" || r.ExternalRef != "" {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	f, err := s.pairedConnectorForm(ctx, r)
	if err != nil {
		return out, err
	}
	if f.state != "open" {
		return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	out = cv1.ConnectorFormView{FormDefinition: f.definition, Destination: f.plan.Destination,
		Operation: f.plan.Operation, OAuth: len(f.oauthProfile) != 0}
	if out.OAuth {
		return out, nil
	}
	key, err := formPrivateKey(s.deps.Sealer, f)
	if err != nil {
		return out, err
	}
	out.PublicKey = key.PublicKey().Bytes()
	out.Context, err = cv1.FormSubmissionContext(f.binding, f.plan, f.definition)
	return out, err //nolint:wrapcheck // context construction already names its failure
}

func formPrivateKey(sealer *seal.Seal, f connectorForm) (*ecdh.PrivateKey, error) {
	if len(f.formKey) == 0 {
		return nil, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	raw, err := sealer.Open(formKeyPurpose, f.binding.Request, f.formKey)
	if err != nil {
		return nil, fmt.Errorf("open form key: %w", err)
	}
	defer clear(raw)
	key, err := ecdh.P256().NewPrivateKey(raw)
	if err != nil {
		return nil, fmt.Errorf("parse form key: %w", err)
	}
	return key, nil
}

func (s connectorFormOps) openFormFields(f connectorForm, ciphertext []byte) (map[string]string, error) {
	key, err := formPrivateKey(s.deps.Sealer, f)
	if err != nil {
		return nil, err
	}
	private, err := hpke.NewDHKEMPrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("prepare form HPKE recipient: %w", err)
	}
	aad, err := cv1.FormSubmissionContext(f.binding, f.plan, f.definition)
	if err != nil {
		return nil, err //nolint:wrapcheck // context construction already names its failure
	}
	const encLen = 65
	if len(ciphertext) <= encLen {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	recipient, err := hpke.NewRecipient(ciphertext[:encLen], private, hpke.HKDFSHA256(), hpke.AES128GCM(), []byte(cv1.FormKeyContext))
	if err != nil {
		return nil, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	raw, err := recipient.Open(aad, ciphertext[encLen:])
	if err != nil {
		return nil, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	defer clear(raw)
	var fields map[string]string
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return fields, nil
}

func encodeConnectorInput(f connectorForm, values map[string]string) ([]byte, error) {
	if !validFormValues(f.definition, values) {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if f.binding.Fields == "" {
		return []byte(values["value"]), nil
	}
	return json.Marshal(values) //nolint:wrapcheck // a bounded map of strings has no marshal failure
}

func validFormValues(definition cv1.FormDefinition, values map[string]string) bool {
	n := 0
	for _, field := range definition.Fields {
		value, ok := values[field.ID]
		if !ok && !field.Required {
			continue
		}
		if !validFormValue(field, value) {
			return false
		}
		n++
	}
	return n == len(values) && n > 0
}

func validFormValue(field cv1.FormField, value string) bool {
	if len(value) == 0 || len(value) > field.Max {
		return false
	}
	switch field.Kind {
	case "json":
		return json.Valid([]byte(value))
	case "bytes":
		raw, err := base64.StdEncoding.Strict().DecodeString(value)
		defer clear(raw)
		return err == nil && len(raw) > 0
	default:
		return validConnectorValue(value)
	}
}
