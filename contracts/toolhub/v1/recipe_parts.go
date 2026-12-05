package v1

import (
	"cmp"
	"reflect"
	"slices"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

type RecipePackaging struct {
	Kind     string           `json:"kind"`
	Image    string           `json:"image,omitempty"`
	Endpoint string           `json:"endpoint,omitempty"`
	Lock     string           `json:"lock,omitempty"`
	Commit   string           `json:"commit,omitempty"`
	Build    *wv1.PackageLock `json:"build,omitempty"`
}

type RecipeLaunch struct {
	Argv        []string             `json:"argv,omitempty"`
	Environment []string             `json:"environment,omitempty"`
	WorkDir     string               `json:"workdir,omitempty"`
	Hosts       []string             `json:"hosts,omitempty"`
	CLI         *wv1.CommandTemplate `json:"cli,omitempty"`
	SSH         *ev1.SSHCommand      `json:"ssh,omitempty"`
	File        *ev1.FileCommand     `json:"file,omitempty"`
	SSE         *ev1.SSEMessages     `json:"sse,omitempty"`
}

type RecipeInventory struct {
	Digest string            `json:"digest,omitempty"`
	Tools  map[string]string `json:"tools,omitempty"`
}

type RecipeRequirement struct {
	ID        string          `json:"id"`
	Recipient RecipeRecipient `json:"recipient,omitzero"`
	Scope     string          `json:"scope,omitempty"`
	Auth      []RecipeAuth    `json:"auth,omitempty"`
	Fields    []RecipeField   `json:"fields,omitempty"`
	Delivery  RecipeDelivery  `json:"delivery,omitzero"`
}

type RecipeRecipient struct {
	Destination string   `json:"destination"`
	Operation   string   `json:"operation"`
	Routes      []string `json:"routes,omitempty"`
}

type RecipeAuth struct {
	Kind  string               `json:"kind"`
	HTTP  *ev1.ConnectorAccess `json:"http,omitempty"`
	OAuth *ev1.RemoteOAuth     `json:"oauth,omitempty"`
}

type RecipeField struct {
	ID             string       `json:"id"`
	Kind           string       `json:"kind"`
	Required       bool         `json:"required"`
	Sensitive      bool         `json:"sensitive"`
	Max            int          `json:"max"`
	Label          cv1.FormText `json:"label,omitzero" yaml:"label"`
	Help           cv1.FormText `json:"help,omitzero" yaml:"help,omitempty"`
	LegacyLabelKey string       `json:"label_key,omitempty" yaml:"-"`
	Mode           string       `json:"mode,omitempty"`
	SourceRule     string       `json:"source_rule,omitempty"`
	Provenance     string       `json:"provenance,omitempty"`
}

type RecipeDelivery struct {
	Kind        string `json:"kind"`
	Environment string `json:"environment,omitempty"`
	Builtin     string `json:"builtin,omitempty"`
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
	adapter := transportAdapters[r.Transport]
	if !slices.Contains(adapter.packaging, r.Packaging.Kind) {
		return ""
	}
	return adapter.executor
}

func (r Recipe) Access() *ev1.ConnectorAccess { return r.auth().HTTP }
func (r Recipe) OAuth() *ev1.RemoteOAuth      { return r.auth().OAuth }

func (r Recipe) auth() RecipeAuth {
	if len(r.Requirements) == 1 && len(r.Requirements[0].Auth) == 1 {
		return r.Requirements[0].Auth[0]
	}
	return RecipeAuth{}
}

func (r Recipe) CredentialFieldIDs() []string {
	fields := []string{}
	for _, requirement := range r.Requirements {
		for _, field := range requirement.Fields {
			fields = append(fields, field.ID)
		}
	}
	return fields
}

func (r Recipe) delivery() RecipeDelivery {
	if len(r.Requirements) == 1 {
		return r.Requirements[0].Delivery
	}
	return RecipeDelivery{}
}

func (r *Recipe) SetOAuth(oauth *ev1.RemoteOAuth) {
	r.Requirements = []RecipeRequirement{oauthRequirement(oauth)}
}

func oauthRequirement(oauth *ev1.RemoteOAuth) RecipeRequirement {
	return RecipeRequirement{ID: "oauth", Scope: oauth.Scope(),
		Recipient: RecipeRecipient{Destination: oauth.Resource, Operation: "mcp"},
		Auth:      []RecipeAuth{{Kind: "oauth", OAuth: oauth}}, Delivery: RecipeDelivery{Kind: "egress-header"}}
}

func HTTPRequirement(access *ev1.ConnectorAccess, environment string) RecipeRequirement {
	kind, delivery := httpCredentialKind(access)
	operation := "mcp"
	if access.RemoteEndpoint == "" {
		operation, delivery = "GET", "bridge-placeholder"
	}
	return RecipeRequirement{ID: "http", Scope: access.Scope(),
		Recipient: RecipeRecipient{Destination: cmp.Or(access.RemoteEndpoint, access.Origin), Operation: operation, Routes: access.Paths},
		Auth:      []RecipeAuth{{Kind: kind, HTTP: access}}, Fields: httpRecipeFields(access),
		Delivery: RecipeDelivery{Kind: delivery, Environment: environment}}
}

func httpCredentialKind(access *ev1.ConnectorAccess) (string, string) {
	switch {
	case access.MTLS != nil:
		return "mtls", "egress-tls"
	case access.Signature != nil:
		return "signature", "signer"
	case access.Basic != nil:
		return "basic", "egress-basic"
	case access.Headers["Authorization"] != "":
		return "bearer", "egress-header"
	default:
		return "static-header", "egress-header"
	}
}

func httpRecipeFields(access *ev1.ConnectorAccess) []RecipeField {
	fields := RecipeFields(strings.Split(access.Fields(), ","))
	var binary []string
	if access.MTLS != nil {
		binary = append(binary, access.MTLS.BinaryFields()...)
	}
	if access.Signature != nil {
		binary = append(binary, access.Signature.Key)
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

func setReviewedField(field *RecipeField, v *ev1.ConnectorVerification) {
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

func RecipeFields(names []string) []RecipeField {
	if len(names) == 0 {
		return nil
	}
	fields := make([]RecipeField, len(names))
	for i, name := range names {
		fields[i] = RecipeField{ID: name, Kind: "text", Required: true, Sensitive: true, Max: 2048, Label: cv1.CredentialFieldLabel(name)}
	}
	return fields
}

// builtinCLIRequirement stays a function rather than a method: Recipe sits
// at the repository's method budget. It answers a reviewed CLI recipe that takes its
// credential from the installation. A release ships its recipes under the
// platform registry, so both reviewed origins qualify.
func builtinCLIRequirement(r Recipe, got RecipeRequirement) bool {
	if r.Registry != "operator" && r.Registry != "platform" {
		return false
	}
	return r.Executor() == "cli" && got.Delivery.Kind == "builtin-cli" &&
		got.Delivery.Builtin != "" && validRecipeFormText(got.Fields)
}

func (r Recipe) supportedRequirement() bool {
	if r.Launch.File != nil {
		return soleRequirementMatches(r.Requirements, fileRequirement(*r.Launch.File))
	}
	if r.Launch.SSH != nil {
		return soleRequirementMatches(r.Requirements, sshRequirement(*r.Launch.SSH))
	}
	if len(r.Requirements) == 0 {
		return true
	}
	if len(r.Requirements) != 1 {
		return false
	}
	got := r.Requirements[0]
	switch {
	case r.Access() != nil:
		return matchesRequirement(got, HTTPRequirement(r.Access(), got.Delivery.Environment))
	case r.OAuth() != nil:
		return matchesRequirement(got, oauthRequirement(r.OAuth()))
	default:
		return builtinCLIRequirement(r, got)
	}
}

func soleRequirementMatches(requirements []RecipeRequirement, expected RecipeRequirement) bool {
	return len(requirements) == 1 && matchesRequirement(requirements[0], expected)
}

func matchesRequirement(got, expected RecipeRequirement) bool {
	if len(got.Fields) != len(expected.Fields) || !validRecipeFormText(got.Fields) {
		return false
	}
	for i, field := range got.Fields {
		expected.Fields[i].Label, expected.Fields[i].Help = field.Label, field.Help
	}
	return reflect.DeepEqual(got, expected)
}

func validRecipeFormText(fields []RecipeField) bool {
	for _, field := range fields {
		if field.LegacyLabelKey != "" || !cv1.ValidFormText(field.Label, field.Help) {
			return false
		}
	}
	return true
}

func sshRequirement(command ev1.SSHCommand) RecipeRequirement {
	return RecipeRequirement{ID: "ssh", Scope: command.Scope(),
		Recipient: RecipeRecipient{Destination: command.Address(), Operation: command.Tool},
		Auth:      []RecipeAuth{{Kind: "signature"}}, Delivery: RecipeDelivery{Kind: "signer"},
		Fields: []RecipeField{{ID: ev1.SSHPrivateKeyField, Kind: "bytes", Required: true, Sensitive: true, Max: 1536, Label: cv1.CredentialFieldLabel(ev1.SSHPrivateKeyField)}}}
}
