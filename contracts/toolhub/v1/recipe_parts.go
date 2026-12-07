package v1

import (
	"reflect"
	"slices"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

// BindRecipeOrigin derives the effective recipe for one credential account.
func BindRecipeOrigin(r Recipe, raw string) (Recipe, error) {
	origin, err := cv1.ConfiguredOrigin(raw, r.Network.Origin.Suffix)
	access := r.Access()
	if err != nil || !OriginPending(r) || r.Executor() != "mcp" || access == nil ||
		access.Destination.Kind != ev1.DestinationHTTPRead || access.Destination.Origin != "" || len(r.Network.Hosts) != 0 {
		return Recipe{}, invalidConnectorOrigin()
	}
	r.Launch.Environment = append(slices.Clone(r.Launch.Environment), r.Network.Origin.Field+"="+origin)
	slices.Sort(r.Launch.Environment)
	bound := *access
	bound.Destination.Origin, bound.Destination.AccountOrigin = origin, true
	r.Network.Hosts = []string{strings.TrimPrefix(origin, "https://") + ":443"}
	account := *r.Account
	account.Access = &bound
	r.Account = &account
	r.Digest = ""
	if !bound.CanVerify() || !r.Compatible() {
		return Recipe{}, invalidConnectorOrigin()
	}
	return r, nil
}

func invalidConnectorOrigin() *herrors.Error {
	return herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("field", "HTTPS origin")
}

func OriginPending(r Recipe) bool {
	return r.Network.Origin.Field != "" && !OriginBound(r)
}

func OriginBound(r Recipe) bool {
	access := r.Access()
	return r.Network.Origin.Field != "" && access != nil && access.Destination.AccountOrigin
}

type RecipeSource struct {
	URL      string           `json:"url,omitempty"`
	Kind     string           `json:"kind"`
	Image    string           `json:"image,omitempty"`
	Endpoint string           `json:"endpoint,omitempty"`
	Lock     string           `json:"lock,omitempty"`
	Commit   string           `json:"commit,omitempty"`
	Build    *wv1.PackageLock `json:"build,omitempty"`
}

type RecipeLaunch struct {
	Transport   string               `json:"transport,omitempty"`
	Argv        []string             `json:"argv,omitempty"`
	Environment []string             `json:"environment,omitempty"`
	WorkDir     string               `json:"workdir,omitempty"`
	CLI         *wv1.CommandTemplate `json:"cli,omitempty"`
	SSH         *ev1.SSHCommand      `json:"ssh,omitempty"`
	File        *ev1.FileCommand     `json:"file,omitempty"`
	SSE         *ev1.SSEMessages     `json:"sse,omitempty"`
}

type RecipeNetwork struct {
	Hosts  []string     `json:"hosts,omitempty"`
	Origin OriginConfig `json:"origin,omitzero"`
}

type OriginConfig struct {
	Field  string `json:"field"`
	Suffix string `json:"suffix,omitempty"`
}

type RecipeInventory struct {
	Digest       string            `json:"digest,omitempty"`
	Tools        map[string]string `json:"tools,omitempty"`
	Descriptions map[string]string `json:"descriptions,omitempty"`
	ReadOnly     []string          `json:"read_only,omitempty"`
}

type RecipeAccount struct {
	ID      string               `json:"id"`
	Access  *ev1.ConnectorAccess `json:"access,omitempty"`
	OAuth   *ev1.RemoteOAuth     `json:"oauth,omitempty"`
	Fields  []cv1.FormField      `json:"fields,omitempty"`
	Builtin string               `json:"builtin,omitempty"`
}

type transportAdapter struct {
	executor  string
	packaging []string
}

var transportAdapters = map[string]transportAdapter{
	"stdio":               {"mcp", []string{"oci", "package", "git", "mcpb"}},
	"streamable-http":     {"remote-mcp", []string{"remote"}},
	"sse":                 {"remote-mcp", []string{"remote"}},
	"adapter:cli":         {"cli", []string{"oci"}},
	"adapter:ssh":         {"command", []string{"remote"}},
	"adapter:trusted-cli": {"command", []string{"package"}},
}

func (r Recipe) Executor() string {
	adapter := transportAdapters[r.Launch.Transport]
	if !slices.Contains(adapter.packaging, r.Source.Kind) {
		return ""
	}
	return adapter.executor
}

func (r Recipe) Access() *ev1.ConnectorAccess {
	if r.Account == nil {
		return nil
	}
	return r.Account.Access
}

func (r Recipe) OAuth() *ev1.RemoteOAuth {
	if r.Account == nil {
		return nil
	}
	return r.Account.OAuth
}

func builtinCredential(r Recipe) string {
	if r.Account == nil {
		return ""
	}
	return r.Account.Builtin
}

func authKind(r Recipe) string {
	switch {
	case r.Launch.File != nil:
		return "static"
	case r.Launch.SSH != nil:
		return "signature"
	case r.OAuth() != nil:
		return "oauth"
	case r.Access() != nil:
		return r.Access().AuthKind()
	default:
		return ""
	}
}

func (r Recipe) CredentialFieldIDs() []string {
	if r.Account == nil {
		return nil
	}
	fields := make([]string, 0, len(r.Account.Fields))
	for _, field := range r.Account.Fields {
		fields = append(fields, field.ID)
	}
	return fields
}

func (r *Recipe) SetOAuth(oauth *ev1.RemoteOAuth) {
	r.Account = &RecipeAccount{ID: "oauth", OAuth: oauth}
}

func SecretAccount(access *ev1.ConnectorAccess, environment string) *RecipeAccount {
	reviewed := *access
	if fields := strings.Split(reviewed.Fields(), ","); environment != "" && len(fields) == 1 {
		reviewed.Application.Environment = map[string]string{environment: fields[0]}
	}
	return &RecipeAccount{ID: "http", Access: &reviewed, Fields: httpRecipeFields(&reviewed)}
}

func httpRecipeFields(access *ev1.ConnectorAccess) []cv1.FormField {
	fields := RecipeFields(strings.Split(access.Fields(), ","))
	var binary []string
	if access.Application.MTLS != nil {
		binary = append(binary, access.Application.MTLS.BinaryFields()...)
	}
	if access.Application.Signature != nil {
		binary = append(binary, access.Application.Signature.Key)
	}
	for i := range fields {
		if slices.Contains(binary, fields[i].ID) {
			fields[i].Kind, fields[i].Max = "bytes", 32768
		}
		if v := access.Verification; v != nil {
			setReviewedField(&fields[i], v)
		}
		if text, ok := access.FieldText[fields[i].ID]; ok {
			fields[i].Label, fields[i].Help = text.Label, text.Help
		}
	}
	return fields
}

func setReviewedField(field *cv1.FormField, v *ev1.ConnectorVerification) {
	field.SourceRule = v.SourceRules[field.ID]
	if slices.Contains(v.Skippable, field.ID) {
		field.Mode = "probe"
	} else if slices.Contains(v.Optional, field.ID) {
		field.Mode, field.Required = "optional", false
	}
	if field.SourceRule != "" || field.Mode != "" {
		field.Provenance = "reviewed peer declaration"
	}
}

func RecipeFields(names []string) []cv1.FormField {
	if len(names) == 0 {
		return nil
	}
	fields := make([]cv1.FormField, len(names))
	for i, name := range names {
		fields[i] = cv1.FormField{ID: name, Kind: "text", Required: true, Sensitive: true, Max: 2048, Label: cv1.CredentialFieldLabel(name)}
	}
	return fields
}

// builtinCLIAccount stays a function rather than a method: Recipe sits
// at the repository's method budget. It answers a reviewed CLI recipe that takes its
// credential from the installation. A release ships its recipes under the
// platform registry, so both reviewed origins qualify.
func builtinCLIAccount(r Recipe, got *RecipeAccount) bool {
	if r.Registry != "operator" && r.Registry != "platform" {
		return false
	}
	return r.Executor() == "cli" && got.ID == "builtin-cli" && got.Builtin != "" && validRecipeFormText(got.Fields)
}

func (r Recipe) supportedAccount() bool {
	if r.Launch.File != nil {
		return matchesAccount(r.Account, fileAccount(*r.Launch.File))
	}
	if r.Launch.SSH != nil {
		return matchesAccount(r.Account, sshAccount())
	}
	got := r.Account
	if got == nil {
		return true
	}
	switch {
	case got.Access != nil:
		if got.ID == "catalog-http" {
			return r.Executor() == "mcp" && got.Access.Destination.Kind == ev1.DestinationHTTPRead && got.Access.CanVerify() &&
				validCatalogAccount(got)
		}
		return matchesAccount(got, SecretAccount(got.Access, ""))
	case got.OAuth != nil:
		return matchesAccount(got, &RecipeAccount{ID: "oauth", OAuth: got.OAuth})
	default:
		return builtinCLIAccount(r, got)
	}
}

func validCatalogAccount(got *RecipeAccount) bool {
	expected := cv1.ConnectorFields(got.Access.Fields())
	form := cv1.FormDefinition{Fields: got.Fields}
	if len(expected) != len(got.Fields) || !form.Valid(cv1.ConnectorBinding{Fields: got.Access.Fields()}, false) || got.OAuth != nil || got.Builtin != "" {
		return false
	}
	for _, field := range got.Fields {
		if got.Access.Application.Environment[field.ID] != field.ID || field.Provenance == "" {
			return false
		}
	}
	return true
}

func matchesAccount(got, expected *RecipeAccount) bool {
	if got == nil || len(got.Fields) != len(expected.Fields) || !validRecipeFormText(got.Fields) {
		return false
	}
	for i, field := range got.Fields {
		expected.Fields[i].Label, expected.Fields[i].Help = field.Label, field.Help
	}
	return reflect.DeepEqual(got, expected)
}

func validRecipeFormText(fields []cv1.FormField) bool {
	for _, field := range fields {
		if !cv1.ValidFormText(field.Label, field.Help) {
			return false
		}
	}
	return true
}

func sshAccount() *RecipeAccount {
	return &RecipeAccount{ID: "ssh",
		Fields: []cv1.FormField{{ID: ev1.SSHPrivateKeyField, Kind: "bytes", Required: true, Sensitive: true, Max: 1536, Label: cv1.CredentialFieldLabel(ev1.SSHPrivateKeyField)}}}
}
