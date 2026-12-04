package svc

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/hpke"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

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
				ID: id, Kind: "text", Required: true, Sensitive: true, Max: 2048, Label: cv1.CredentialFieldLabel(id)})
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
	if r.Loopback {
		out.ticket, err = sealer.Seal(connectorTicketPurpose, r.Binding.Request, []byte(rand.Text()))
		if err != nil {
			return out, fmt.Errorf("seal form ticket: %w", err)
		}
	}
	if r.OAuth != nil {
		return out, nil
	}
	out.key, err = newFormKey(sealer, r.Binding.Request)
	return out, err
}

func newFormKey(sealer *seal.Seal, request string) ([]byte, error) {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate form key: %w", err)
	}
	private := key.Bytes()
	defer clear(private)
	return sealer.Seal(formKeyPurpose, request, private) //nolint:wrapcheck // seal identifies the failed operation
}

func (s connectorFormOps) connectorFormView(ctx context.Context, r cv1.SubmitConnectorFormReq) (cv1.ConnectorFormView, error) {
	var out cv1.ConnectorFormView
	if len(r.Ciphertext) != 0 || r.AccountRef+r.ExternalRef != "" || r.Cancel || r.RetryLaunch {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return intakeBrowserView(ctx, s, r)
}

func intakeBrowserView(ctx context.Context, s connectorFormOps, r cv1.SubmitConnectorFormReq) (cv1.ConnectorFormView, error) {
	if r.BeginBrowser || !r.Loopback && r.StatusOnly {
		view, found, err := browserPairingView(ctx, s, r)
		if found || err != nil {
			return view, err
		}
		r.BeginBrowser = false
	}
	f, err := s.pairedConnectorForm(ctx, r)
	if err != nil {
		return cv1.ConnectorFormView{}, err
	}
	if !f.acceptsFields() && r.BrowserSession == "" && !r.StatusOnly {
		return cv1.ConnectorFormView{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return formViewForState(ctx, s, f)
}

func formViewForState(ctx context.Context, s connectorFormOps, f connectorForm) (cv1.ConnectorFormView, error) {
	out := cv1.ConnectorFormView{FormDefinition: f.definition, Destination: f.plan.Destination,
		Operation: f.plan.Operation, OAuth: len(f.oauthProfile) != 0,
		Snapshot: cv1.FormSnapshot{Step: "check", State: f.status(s.deps.Now()).State, ExpiresAt: f.expires, PollAfterMS: 1500,
			Revision: f.revision, Needed: f.needed, Reason: f.reason}}
	out.PriorAccount = ""
	if f.plan.Capabilities != "" {
		out.Rights = strings.Split(f.plan.Capabilities, ",")
	}
	if f.state == "ready" {
		out.AccountLabel = f.version.providerLabel
	}
	if f.received != "" {
		out.Snapshot.Received = cv1.ConnectorFields(f.received)
	}
	if len(out.Screens) == 0 && !out.ValidGroups() {
		out.Screens = out.StandardScreens(out.OAuth)
	}
	out, progressErr := formActivationSnapshot(ctx, s, f, out)
	if progressErr != nil || !f.acceptsFields() {
		return out, progressErr
	}
	if out.OAuth {
		return (connectorDeviceOps{connectorOAuthOps{s}}).oauthFormSnapshot(ctx, f, out)
	}
	out.Snapshot.Step = "input"
	key, err := formPrivateKey(s.deps.Sealer, f)
	if err != nil {
		return out, err
	}
	out.PublicKey = key.PublicKey().Bytes()
	out.Context, err = cv1.FormAttemptContext(f.binding, f.plan, f.definition, f.revision)
	return out, err //nolint:wrapcheck // context construction already names its failure
}

func formActivationSnapshot(ctx context.Context, s connectorFormOps, f connectorForm, out cv1.ConnectorFormView) (cv1.ConnectorFormView, error) {
	if s.deps.Progress == nil || !f.plan.Valid() || f.definition.PriorAccount != "" && f.state != "ready" {
		return out, nil
	}
	state, err := s.deps.Progress(ctx, cv1.FormProgressReq{Binding: f.bindingWithPlan()})
	if err != nil {
		return out, fmt.Errorf("read verified connector progress: %w", err)
	}
	out.Snapshot.Activation, out.Snapshot.Attempt = state.State, state.Attempt
	return out, nil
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
	aad, err := cv1.FormAttemptContext(f.binding, f.plan, f.definition, f.revision)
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
	return decodeAttemptFields(f, raw)
}

func decodeFormFields(definition cv1.FormDefinition, raw []byte) (map[string]string, error) {
	return decodeAttemptFields(connectorForm{definition: definition}, raw)
}

func decodeAttemptFields(f connectorForm, raw []byte) (map[string]string, error) {
	definition := f.definition
	var fields map[string]string
	if definition.Recipient.Confirm || slices.ContainsFunc(definition.Fields, func(f cv1.FormField) bool { return f.Mode == "probe" }) {
		var envelope struct {
			Values           map[string]string
			Skipped          []string
			ConfirmRecipient bool
		}
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if d.Decode(&envelope) != nil || d.Decode(new(any)) != io.EOF || !definition.Recipient.AllowsSubmission(envelope.ConfirmRecipient) ||
			!formDecisionsWithRetained(f, envelope.Values, envelope.Skipped) {
			return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		return envelope.Values, nil
	}
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if !validFormDecisions(definition, fields, nil) {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return fields, nil
}

func formDecisionsWithRetained(f connectorForm, values map[string]string, skipped []string) bool {
	copyFields := make(map[string]string, len(values))
	for id, value := range values {
		copyFields[id] = value
	}
	if f.received != "" {
		for _, id := range cv1.ConnectorFields(f.received) {
			copyFields[id] = values[id]
		}
	}
	return values != nil && validFormDecisions(f.definition, copyFields, skipped)
}

func validFormDecisions(definition cv1.FormDefinition, values map[string]string, skipped []string) bool {
	if values == nil {
		return false
	}
	skip := make(map[string]bool, len(skipped))
	for _, id := range skipped {
		if skip[id] {
			return false
		}
		skip[id] = true
	}
	for _, field := range definition.Fields {
		_, submitted := values[field.ID]
		if skip[field.ID] {
			if field.Mode != "probe" || submitted {
				return false
			}
			delete(skip, field.ID)
		} else if !submitted && field.Mode == "probe" {
			return false
		}
	}
	return len(skip) == 0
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
		if !ok && (field.Mode == "optional" || field.Mode == "probe" || field.Mode == "" && !field.Required) {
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
	if len(value) == 0 || field.Kind != "bytes" && len(value) > field.Max {
		return false
	}
	switch field.Kind {
	case "json":
		return json.Valid([]byte(value))
	case "bytes":
		raw, err := base64.StdEncoding.Strict().DecodeString(value)
		defer clear(raw)
		return err == nil && len(raw) > 0 && len(raw) <= field.Max
	default:
		return validConnectorValue(value)
	}
}
