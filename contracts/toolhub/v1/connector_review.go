package v1

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/locale"
)

// ConnectorReview is the exact recipe and scope attached to an owner answer.
type ConnectorReview struct {
	Target, Passport, Prior                 string
	Source, Publisher                       string
	SourceRenamed, SecretRemoved, Lookalike bool
	Recipe                                  Recipe
	Installed                               bool
	DraftDigest                             string            `json:",omitempty"`
	Changes                                 []string          `json:",omitempty"`
	Baseline                                *Recipe           `json:"-"`
	Retire                                  bool              `json:",omitempty"`
	Rotates                                 string            `json:",omitempty"`
	Language                                locale.Lang       `json:",omitempty"`
	Facts                                   []ev1.CatalogFact `json:",omitempty"`
	ProposedTools                           bool              `json:",omitempty"`
	OriginTemplate                          *Recipe           `json:"-"`
	connectionTools                         map[string]string
}

func (r *ConnectorReview) SelectConnectionTools(grants []string, selected bool) {
	r.connectionTools = make(map[string]string)
	if !selected || !slices.Contains(grants, ConnectorUse) {
		return
	}
	for tool, capability := range r.Recipe.Inventory.Tools {
		if grant := connectorToolGrant(capability); slices.Contains(grants, grant) {
			r.connectionTools[tool] = grant
		}
	}
}

func (r ConnectorReview) Scope() string {
	if file := r.Recipe.Launch.File; file != nil {
		return file.Scope()
	}
	if ssh := r.Recipe.Launch.SSH; ssh != nil {
		return ssh.Scope()
	}
	if oauth := r.Recipe.OAuth(); oauth != nil {
		return oauth.Scope()
	}
	return r.Recipe.Access().Scope()
}

func (r ConnectorReview) ReviewInventory(action, run, key string) (ConnectorReview, error) {
	if action == "" {
		return r, nil
	}
	executor := r.Recipe.Executor()
	if action != "review" || run == "" || key == "" || executor != "mcp" && executor != "remote-mcp" {
		return r, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	recipe := &r.Recipe
	digest := sha256.Sum256([]byte(run + "\x00" + key))
	recipe.Version = recipe.Version[:min(150, len(recipe.Version))] + fmt.Sprintf("+review.%x", digest[:8])
	recipe.Digest = ""
	recipe.Inventory = RecipeInventory{}
	r.Installed = false
	return r, nil
}

func (r ConnectorReview) DiscoversOAuth() bool {
	return !r.Installed && r.Recipe.Source.Endpoint != "" && r.Recipe.OAuth() == nil
}

func (r ConnectorReview) MatchesOAuthDraft(raw []byte) bool {
	draft, err := DecodeRecipe(raw)
	return err == nil && r.Prior != "" && r.Recipe.OAuth() != nil && draft.OAuth() != nil &&
		draft.OAuth().Scope() == r.Recipe.OAuth().Scope()
}

func (r ConnectorReview) DiscoveredTools(prior, inventory string, schemas map[string]json.RawMessage, descriptions map[string]string, readonly []string) (ConnectorReview, error) {
	if r.OriginTemplate != nil {
		r.Recipe = *r.OriginTemplate
	}
	r.Prior, r.Recipe.Inventory.Digest = cmp.Or(r.Prior, prior), inventory
	r.Recipe.Inventory.Tools = make(map[string]string, len(schemas))
	for name := range schemas {
		if !ValidToolName(name) {
			return r, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		r.Recipe.Inventory.Tools[name] = ConnectorUse
	}
	r.Recipe.Inventory.Descriptions, r.Recipe.Inventory.ReadOnly = descriptions, readonly
	return r, nil
}

func (r ConnectorReview) Preview(lang locale.Lang) (string, string, error) {
	r.Language = lang
	raw, err := json.Marshal(r.approval())
	if err != nil || len(raw) > 16384 {
		return "", "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if r.Retire {
		return string(raw), locale.T(lang, "tool.connector-recipe-retire", "recipe", r.Recipe.Ref()), nil
	}
	prompt, err := r.previewConnection(lang)
	if r.Publisher != "" {
		prompt += "\n" + locale.T(lang, "tool.connector-publisher", "publisher", r.Publisher)
	}
	for _, warning := range []struct {
		show bool
		key  string
	}{
		{r.SourceRenamed, "tool.connector-source-renamed"}, {r.SecretRemoved, "tool.connector-source-secret"}, {r.Lookalike, "tool.connector-source-lookalike"},
	} {
		if warning.show {
			prompt += "\n" + locale.T(lang, warning.key)
		}
	}
	return string(raw), r.previewChanges(lang) + prompt, err
}

func (r ConnectorReview) previewChanges(lang locale.Lang) string {
	if len(r.Changes) == 0 {
		return ""
	}
	labels := make([]string, 0, len(r.Changes))
	var details strings.Builder
	for _, change := range r.Changes {
		label := locale.T(lang, "tool.connector-change-"+change)
		labels = append(labels, label)
		if r.Baseline != nil {
			before, after := recipeChangeSummary(*r.Baseline, change), recipeChangeSummary(r.Recipe, change)
			if before != after {
				fmt.Fprintf(&details, "\n%s: %q → %q", label, limitChangeSummary(before), limitChangeSummary(after))
			}
			if change == "inventory" {
				details.WriteString(descriptionChanges(r.Baseline.Inventory.Descriptions, r.Recipe.Inventory.Descriptions))
			}
		}
	}
	return locale.T(lang, "tool.connector-recipe-changes", "changes", strings.Join(labels, ", ")) + details.String() + "\n"
}

// descriptionChanges shows how the reviewed tool text changed between the
// approved baseline and the revision under review.
func descriptionChanges(before, after map[string]string) string {
	var text strings.Builder
	for _, name := range slices.Sorted(maps.Keys(after)) {
		if before[name] != after[name] {
			fmt.Fprintf(&text, "\n%s: %q → %q", name, limitChangeSummary(before[name]), limitChangeSummary(after[name]))
		}
	}
	return text.String()
}

func (r ConnectorReview) previewConnection(lang locale.Lang) (string, error) {
	inventory := r.connectionTools
	if inventory == nil {
		inventory = r.Recipe.Inventory.Tools
	}
	tools := strings.Join(slices.Sorted(maps.Keys(inventory)), ", ")
	effects := inventoryEffects(lang, inventory, r.Recipe.Inventory.ReadOnly)
	if r.Installed {
		rights := strings.Join(slices.Compact(slices.Sorted(maps.Values(inventory))), ", ")
		peer := r.Recipe.Source.Endpoint
		if access := r.Recipe.Access(); access != nil {
			peer = cmp.Or(peer, access.Destination.Origin)
		}
		prompt := locale.T(lang, "tool.connector-approval", "target", r.Target, "recipe", r.Recipe.Ref(), "tools", tools,
			"rights", rights, "peer", peer, "fields", strings.Join(r.Recipe.CredentialFieldIDs(), ", "))
		details, err := reviewedCredentialDetails(lang, r.Recipe)
		return prompt + effects + details + r.previewDescriptions(lang), err
	}
	message := r.launchReviewMessage()
	peer, issuer, scopes := r.Recipe.Source.Endpoint, "", ""
	if access := r.Recipe.Access(); access != nil && r.Prior == "" {
		message, peer = credentialReviewPrompt(access)
		peer = cmp.Or(peer, r.Recipe.Network.Origin.Field)
	}
	command, probe := "", ""
	if ssh := r.Recipe.Launch.SSH; ssh != nil {
		argv, err := ssh.ProbeArgv()
		if err != nil {
			return "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		message, peer = "tool.ssh-command-review", ssh.User+"@"+ssh.Address()
		command, probe = fmt.Sprintf("%q", ssh.Launch.Argv), fmt.Sprintf("%q", argv)
	}
	if oauth := r.Recipe.OAuth(); oauth != nil && (r.Prior == "" || len(r.Recipe.Inventory.Tools) == 0) {
		message, issuer = "tool.connector-oauth-review", oauth.Issuer
		scopes = cmp.Or(strings.Join(oauth.Scopes, ", "), locale.T(lang, "tool.connector-oauth-default-scope"))
	}
	prompt := locale.T(lang, message, "target", r.Target, "recipe", r.Recipe.Ref(), "image", r.Recipe.Source.Image,
		"peer", peer, "tools", cmp.Or(tools, locale.T(lang, "tool.connector-probe-only")),
		"fields", strings.Join(r.Recipe.CredentialFieldIDs(), ", "), "source", r.Source, "issuer", issuer, "scopes", scopes, "command", command, "probe", probe)
	details, err := reviewedCredentialDetails(lang, r.Recipe)
	if err != nil {
		return "", err
	}
	return prompt + effects + details + r.previewFacts(lang) + r.previewDescriptions(lang), nil
}

func inventoryEffects(lang locale.Lang, tools map[string]string, readonly []string) string {
	if len(tools) == 0 {
		return ""
	}
	var reads, writes []string
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		if slices.Contains(readonly, name) {
			reads = append(reads, name)
		} else {
			writes = append(writes, name)
		}
	}
	return "\n" + locale.T(lang, "tool.connector-tool-effects", "read", strings.Join(reads, ", "), "write", strings.Join(writes, ", "))
}

func (r ConnectorReview) previewFacts(lang locale.Lang) string {
	if len(r.Facts) == 0 {
		return ""
	}
	var text strings.Builder
	source := r.Source
	if r.Recipe.Source.Commit != "" {
		source += " @ " + r.Recipe.Source.Commit
	}
	text.WriteString("\n" + locale.T(lang, "tool.connector-launch-facts",
		"args", fmt.Sprintf("%q", r.Recipe.Launch.Argv), "hosts", cmp.Or(strings.Join(r.Recipe.Network.Hosts, ", "), r.Recipe.Network.Origin.Suffix), "source", source))
	for _, fact := range r.Facts {
		kind := "fact"
		if fact.Proposed {
			kind = "proposed"
		}
		text.WriteString("\n" + locale.T(lang, "tool.connector-configuration-fact",
			"name", fact.Name, "role", fact.Role, "source", fact.Source, "kind", kind))
	}
	if access := r.Recipe.Access(); access != nil && access.Verification != nil {
		text.WriteString("\n" + locale.T(lang, "tool.connector-proposed-check",
			"peer", cmp.Or(access.Destination.Origin, r.Recipe.Network.Origin.Field), "path", access.Verification.Path))
	}
	if r.ProposedTools {
		text.WriteString("\n" + locale.T(lang, "tool.connector-proposed-tools"))
	}
	return text.String()
}

// previewDescriptions shows descriptions and their findings in the owner review.
func (r ConnectorReview) previewDescriptions(lang locale.Lang) string {
	descriptions := r.Recipe.Inventory.Descriptions
	if len(descriptions) == 0 {
		return ""
	}
	peers := slices.Collect(maps.Keys(r.Recipe.Inventory.Tools))
	var text strings.Builder
	for _, name := range slices.Sorted(maps.Keys(descriptions)) {
		description := descriptions[name]
		key, flags := "tool.connector-tool-description", ""
		if findings := ScanToolDescription(name, description, peers); len(findings) != 0 {
			key, flags = "tool.connector-tool-scan", strings.Join(findings, ", ")
		}
		text.WriteString("\n" + locale.T(lang, key, "tool", name, "flags", flags, "description", limitChangeSummary(description)))
	}
	return text.String()
}

func reviewedCredentialDetails(lang locale.Lang, recipe Recipe) (string, error) {
	text := reviewedFormText(recipe)
	if access := recipe.Access(); access != nil && access.Destination.RemoteEndpoint != "" {
		authority := cv1.RecipientAuthority(access.Destination.RemoteEndpoint)
		if authority == "" {
			return "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		text = "\n" + locale.T(lang, "tool.credential-recipient", "authority", authority) + text
	}
	return text, nil
}

func (r ConnectorReview) launchReviewMessage() string {
	switch {
	case r.Prior != "":
		return "tool.connector-inventory-review"
	case r.Recipe.Source.Endpoint != "":
		return "tool.connector-peer-review"
	case r.Source == "":
		return "tool.connector-local-recipe-review"
	default:
		return "tool.connector-image-review"
	}
}

func reviewedFormText(recipe Recipe) string {
	var text strings.Builder
	if recipe.Account == nil {
		return ""
	}
	for _, field := range recipe.Account.Fields {
		if field.Label == cv1.CredentialFieldLabel(field.ID) && field.Help == (cv1.FormText{}) {
			continue
		}
		fmt.Fprintf(&text, "\n%s [EN] %s", field.ID, strings.TrimSpace(field.Label.EN+" "+field.Help.EN))
		fmt.Fprintf(&text, "\n%s [RU] %s", field.ID, strings.TrimSpace(field.Label.RU+" "+field.Help.RU))
	}
	return text.String()
}

func (r ConnectorReview) approval() ConnectorReview {
	if r.Installed && r.Prior == "" {
		recipe := r.Recipe
		r.Recipe = Recipe{Registry: recipe.Registry, Name: recipe.Name, Version: recipe.Version, Digest: recipe.Digest}
	}
	return r
}

func credentialReviewPrompt(access *ev1.ConnectorAccess) (string, string) {
	if access.Destination.RemoteEndpoint == "" {
		return "tool.credential-connector-review", access.Destination.Origin
	}
	if access.Application.Basic != nil {
		return "tool.remote-basic-review", access.Destination.RemoteEndpoint
	}
	return "tool.remote-credential-review", access.Destination.RemoteEndpoint
}

func DecodeConnectorReview(raw string) (ConnectorReview, error) {
	target := ""
	if !strings.HasPrefix(raw, "{") {
		target, raw, _ = strings.Cut(raw, "/")
	}
	var out ConnectorReview
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return out, fmt.Errorf("decode connector review: %w", err)
	}
	if target != "" && target != out.Target {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return out, nil
}
