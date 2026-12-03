package v1

import (
	"bytes"
	"encoding/json"
	"fmt"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
)

// legacyRecipe decodes already-approved revisions and in-flight owner decisions.
type legacyRecipe struct {
	Registry     string               `json:"registry"`
	Name         string               `json:"name"`
	Version      string               `json:"version"`
	Description  string               `json:"description"`
	Image        string               `json:"image"`
	RemoteURL    string               `json:"remote_url"`
	OAuth        *ev1.RemoteOAuth     `json:"oauth"`
	Access       *ev1.ConnectorAccess `json:"access"`
	PeerEnv      string               `json:"peer_env"`
	PackageKey   string               `json:"package_key"`
	Command      json.RawMessage      `json:"command"`
	Executor     string               `json:"executor"`
	Argv         []string             `json:"argv"`
	WorkDir      string               `json:"work_dir"`
	Inventory    string               `json:"inventory"`
	Tools        map[string]string    `json:"tools"`
	Hosts        []string             `json:"hosts"`
	SecretFields []string             `json:"secret_fields"`
	Credential   string               `json:"credential"`
	Digest       string               `json:"digest"`
}

func (r *Recipe) UnmarshalJSON(raw []byte) error {
	var shape struct{ Packaging json.RawMessage }
	if err := json.Unmarshal(raw, &shape); err != nil {
		return fmt.Errorf("identify recipe encoding: %w", err)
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
		return nil
	}
	var old legacyRecipe
	if err := decoder.Decode(&old); err != nil {
		return fmt.Errorf("decode stored flat recipe: %w", err)
	}
	*r = old.structured()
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
	if old.Access != nil {
		req := HTTPRequirement(old.Access, old.PeerEnv)
		req.Fields = RecipeFields(old.SecretFields)
		requirements = append(requirements, req)
	}
	if old.OAuth != nil {
		requirements = append(requirements, oauthRequirement(old.OAuth))
	}
	if old.Credential != "" || old.Access == nil && (len(old.SecretFields) != 0 || old.PeerEnv != "") {
		req := RecipeRequirement{ID: "catalog", Fields: RecipeFields(old.SecretFields)}
		if old.Credential != "" {
			req.ID, req.Delivery = "builtin-cli", RecipeDelivery{Kind: "builtin-cli", Builtin: old.Credential}
		}
		requirements = append(requirements, req)
	}
	return requirements
}
