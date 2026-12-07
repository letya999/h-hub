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

const RecipeOriginArgument = "{origin}"

// BindRecipeOrigin derives the effective recipe for one credential account.
func BindRecipeOrigin(r Recipe, raw string) (Recipe, error) {
	origin, err := cv1.ConfiguredOrigin(raw, r.OriginSuffix)
	access := r.Access()
	if err != nil || !r.originTemplate() {
		return Recipe{}, invalidConnectorOrigin()
	}
	if r.OriginField != "" {
		r.Launch.Environment = slices.Clone(r.Launch.Environment)
		r.Launch.Environment = append(r.Launch.Environment, r.OriginField+"="+origin)
		slices.Sort(r.Launch.Environment)
	} else {
		argv, ok := recipeOriginArguments(r.Launch.Argv, origin)
		if !ok {
			return Recipe{}, invalidConnectorOrigin()
		}
		r.Launch.Argv = argv
	}
	bound := *access
	bound.Origin, bound.AccountOrigin = origin, true
	r.Launch.Hosts = []string{strings.TrimPrefix(origin, "https://") + ":443"}
	r.Requirements = slices.Clone(r.Requirements)
	r.Requirements[0].Access = &bound
	r.OriginSetup, r.Digest = "bound", ""
	if !bound.CanVerify() || !r.Compatible() {
		return Recipe{}, invalidConnectorOrigin()
	}
	return r, nil
}

func invalidConnectorOrigin() *herrors.Error {
	return herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("field", "HTTPS origin")
}

func (r Recipe) originTemplate() bool {
	access := r.Access()
	return r.OriginSetup == "required" && r.Executor() == "mcp" && access != nil &&
		access.Kind == ev1.DestinationHTTPRead && access.Origin == "" && len(r.Launch.Hosts) == 0
}

func recipeOriginArguments(args []string, origin string) ([]string, bool) {
	argv, used := slices.Clone(args), false
	for i, arg := range argv {
		path, ok := strings.CutPrefix(arg, RecipeOriginArgument)
		if !ok {
			continue
		}
		if i == 0 || path != "" && !ev1.ConnectorRoute(path) {
			return nil, false
		}
		argv[i], used = origin+path, true
	}
	return argv, used
}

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
	Digest       string            `json:"digest,omitempty"`
	Tools        map[string]string `json:"tools,omitempty"`
	Descriptions map[string]string `json:"descriptions,omitempty"`
	ReadOnly     []string          `json:"read_only,omitempty"`
}

type RecipeRequirement struct {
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
	adapter := transportAdapters[r.Transport]
	if !slices.Contains(adapter.packaging, r.Packaging.Kind) {
		return ""
	}
	return adapter.executor
}

func (r Recipe) Access() *ev1.ConnectorAccess { return requirement(r).Access }
func (r Recipe) OAuth() *ev1.RemoteOAuth      { return requirement(r).OAuth }

func requirement(r Recipe) RecipeRequirement {
	if len(r.Requirements) == 1 {
		return r.Requirements[0]
	}
	return RecipeRequirement{}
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
	fields := []string{}
	for _, requirement := range r.Requirements {
		for _, field := range requirement.Fields {
			fields = append(fields, field.ID)
		}
	}
	return fields
}

func (r *Recipe) SetOAuth(oauth *ev1.RemoteOAuth) {
	r.Requirements = []RecipeRequirement{{ID: "oauth", OAuth: oauth}}
}

func HTTPRequirement(access *ev1.ConnectorAccess, environment string) RecipeRequirement {
	reviewed := *access
	if fields := strings.Split(reviewed.Fields(), ","); environment != "" && len(fields) == 1 {
		reviewed.Environment = map[string]string{environment: fields[0]}
	}
	return RecipeRequirement{ID: "http", Access: &reviewed, Fields: httpRecipeFields(&reviewed)}
}

func httpRecipeFields(access *ev1.ConnectorAccess) []cv1.FormField {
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

// builtinCLIRequirement stays a function rather than a method: Recipe sits
// at the repository's method budget. It answers a reviewed CLI recipe that takes its
// credential from the installation. A release ships its recipes under the
// platform registry, so both reviewed origins qualify.
func builtinCLIRequirement(r Recipe, got RecipeRequirement) bool {
	if r.Registry != "operator" && r.Registry != "platform" {
		return false
	}
	return r.Executor() == "cli" && got.ID == "builtin-cli" && got.Builtin != "" && validRecipeFormText(got.Fields)
}

func (r Recipe) supportedRequirement() bool {
	if r.Launch.File != nil {
		return soleRequirementMatches(r.Requirements, fileRequirement(*r.Launch.File))
	}
	if r.Launch.SSH != nil {
		return soleRequirementMatches(r.Requirements, sshRequirement())
	}
	if len(r.Requirements) == 0 {
		return true
	}
	if len(r.Requirements) != 1 {
		return false
	}
	got := requirement(r)
	switch {
	case got.Access != nil:
		if got.ID == "catalog-http" {
			return r.Executor() == "mcp" && got.Access.Kind == ev1.DestinationHTTPRead && got.Access.CanVerify() &&
				validCatalogRequirement(got)
		}
		return matchesRequirement(got, HTTPRequirement(got.Access, ""))
	case got.OAuth != nil:
		return matchesRequirement(got, RecipeRequirement{ID: "oauth", OAuth: got.OAuth})
	default:
		return builtinCLIRequirement(r, got)
	}
}

func validCatalogRequirement(got RecipeRequirement) bool {
	expected := cv1.ConnectorFields(got.Access.Fields())
	form := cv1.FormDefinition{Fields: got.Fields}
	if len(expected) != len(got.Fields) || !form.Valid(cv1.ConnectorBinding{Fields: got.Access.Fields()}, false) || got.OAuth != nil || got.Builtin != "" {
		return false
	}
	for _, field := range got.Fields {
		if got.Access.Environment[field.ID] != field.ID || field.Provenance == "" {
			return false
		}
	}
	return true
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

func validRecipeFormText(fields []cv1.FormField) bool {
	for _, field := range fields {
		if !cv1.ValidFormText(field.Label, field.Help) {
			return false
		}
	}
	return true
}

func sshRequirement() RecipeRequirement {
	return RecipeRequirement{ID: "ssh",
		Fields: []cv1.FormField{{ID: ev1.SSHPrivateKeyField, Kind: "bytes", Required: true, Sensitive: true, Max: 1536, Label: cv1.CredentialFieldLabel(ev1.SSHPrivateKeyField)}}}
}
