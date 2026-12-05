package v1

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/locale"
)

// legacyRecipe decodes already-approved revisions and in-flight owner decisions.
type legacyRecipe struct {
	Registry     string            `json:"registry"`
	Name         string            `json:"name"`
	Version      string            `json:"version"`
	Description  string            `json:"description"`
	Image        string            `json:"image"`
	RemoteURL    string            `json:"remote_url"`
	PeerEnv      string            `json:"peer_env"`
	PackageKey   string            `json:"package_key"`
	Command      json.RawMessage   `json:"command"`
	Executor     string            `json:"executor"`
	Argv         []string          `json:"argv"`
	WorkDir      string            `json:"work_dir"`
	Inventory    string            `json:"inventory"`
	Tools        map[string]string `json:"tools"`
	Hosts        []string          `json:"hosts"`
	SecretFields []string          `json:"secret_fields"`
	Credential   string            `json:"credential"`
	Digest       string            `json:"digest"`
}

func RecipeNeedsReview(err error) bool {
	var refusal *herrors.Error
	return errors.As(err, &refusal) && refusal.Code == herrors.CodeInvalid &&
		refusal.Key == "err.connector-needs-review" && refusal.Args["part"] == "access"
}

func (r *Recipe) UnmarshalJSON(raw []byte) error {
	var shape struct {
		Packaging json.RawMessage
		Access    json.RawMessage `json:"access"`
		OAuth     json.RawMessage `json:"oauth"`
	}
	if err := json.Unmarshal(raw, &shape); err != nil {
		return fmt.Errorf("identify recipe encoding: %w", err)
	}
	if shape.Packaging == nil && (shape.Access != nil || shape.OAuth != nil) {
		// The flat shape cannot name a reviewed recipient, so its access is
		// not carried forward: the recipe is reviewed again instead.
		needs := herrors.New(herrors.CodeInvalid, "err.connector-needs-review")
		needs.Args = map[string]any{"part": "access"}
		return needs
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if shape.Packaging != nil {
		type wire Recipe
		var parsed struct {
			wire
			Launch struct {
				RecipeLaunch
				Retired json.RawMessage `json:"command"`
			} `json:"launch"`
		}
		if err := decoder.Decode(&parsed); err != nil {
			return fmt.Errorf("decode structured recipe: %w", err)
		}
		*r = Recipe(parsed.wire)
		r.Launch = parsed.Launch.RecipeLaunch
		if len(parsed.Launch.Retired) != 0 {
			r.Transport = "retired:command"
		}
		return normalizeStoredFormText(r)
	}
	var old legacyRecipe
	if err := decoder.Decode(&old); err != nil {
		return fmt.Errorf("decode stored flat recipe: %w", err)
	}
	*r = old.structured()
	return nil
}

func normalizeStoredFormText(r *Recipe) error {
	for _, requirement := range r.Requirements {
		for i := range requirement.Fields {
			if err := normalizeStoredFieldText(&requirement.Fields[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

func normalizeStoredFieldText(f *RecipeField) error {
	if f.LegacyLabelKey == "" {
		return nil
	}
	if f.Label != (cv1.FormText{}) || f.Help != (cv1.FormText{}) {
		return fmt.Errorf("stored credential field has conflicting presentation")
	}
	switch f.LegacyLabelKey {
	case "form.credential.field":
		f.Label = cv1.CredentialFieldLabel(f.ID)
	case "form.token":
		f.Label = cv1.FormText{EN: locale.T(locale.EN, f.LegacyLabelKey), RU: locale.T(locale.RU, f.LegacyLabelKey)}
	default:
		return fmt.Errorf("stored credential field has an unsupported label key")
	}
	f.LegacyLabelKey = ""
	return nil
}

func (old legacyRecipe) structured() Recipe {
	pack, transport := old.launch()
	return Recipe{Registry: old.Registry, Name: old.Name, Version: old.Version, Description: old.Description,
		Packaging: pack, Transport: transport, Launch: RecipeLaunch{Argv: old.Argv, WorkDir: old.WorkDir, Hosts: old.Hosts},
		Inventory: RecipeInventory{Digest: old.Inventory, Tools: old.Tools}, Requirements: old.requirements(), Digest: old.Digest}
}

func (old legacyRecipe) launch() (RecipePackaging, string) {
	pack := RecipePackaging{Image: old.Image, Lock: old.PackageKey, Endpoint: old.RemoteURL}
	switch old.Executor {
	case "mcp":
		pack.Kind = "oci"
		if old.PackageKey != "" {
			pack.Kind = "package"
		}
		return pack, "stdio"
	case "remote-mcp":
		pack.Kind = "remote"
		return pack, "streamable-http"
	case "cli":
		pack.Kind = "oci"
		return pack, "adapter:cli"
	case "command":
		return pack, "retired:command"
	default:
		return pack, ""
	}
}

func (old legacyRecipe) requirements() []RecipeRequirement {
	var requirements []RecipeRequirement
	if old.Credential != "" || len(old.SecretFields) != 0 || old.PeerEnv != "" {
		req := RecipeRequirement{ID: "catalog", Fields: RecipeFields(old.SecretFields)}
		if old.Credential != "" {
			req.ID, req.Delivery = "builtin-cli", RecipeDelivery{Kind: "builtin-cli", Builtin: old.Credential}
		}
		requirements = append(requirements, req)
	}
	return requirements
}
