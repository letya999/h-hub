// Package registry decodes the wire format of bundled connector recipe records.
package registry

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

type registryDocument struct {
	Servers []json.RawMessage `json:"servers"`
}

type registryEnvelope struct {
	Server Server `json:"server"`
}

type Server struct {
	Name        string         `json:"name"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Version     string         `json:"version"`
	Packages    []registryPkg  `json:"packages"`
	Meta        map[string]any `json:"_meta"`
}

type registryPkg struct {
	RegistryType string `json:"registryType"`
	Identifier   string `json:"identifier"`
	RuntimeHint  string `json:"runtimeHint"`
	RuntimeArgs  []struct {
		Default  string `json:"default"`
		IsSecret bool   `json:"isSecret"`
	} `json:"runtimeArguments"`
	Transport struct {
		Type string `json:"type"`
	} `json:"transport"`
	Environment []struct {
		Name     string `json:"name"`
		IsSecret bool   `json:"isSecret"`
	} `json:"environmentVariables"`
}

func Decode(data []byte) ([]Server, error) {
	var doc registryDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("decode registry entry: %w", err)
	}
	out := make([]Server, 0, len(doc.Servers))
	for _, raw := range doc.Servers {
		var envelope registryEnvelope
		if err := json.Unmarshal(raw, &envelope); err == nil && envelope.Server.Name != "" {
			out = append(out, envelope.Server)
			continue
		}
		var direct Server
		if err := json.Unmarshal(raw, &direct); err == nil && direct.Name != "" {
			out = append(out, direct)
		}
	}
	return out, nil
}

var imageDigestPin = regexp.MustCompile(`^[a-z0-9]+([.-][a-z0-9]+)*(:[0-9]+)?(/[a-z0-9]+([._-]+[a-z0-9]+)*)+@sha256:[0-9a-f]{64}$`)

// draftRecipe derives the launch data from the structured record only. Every
// collection that affects the digest is sorted before encoding.
func Draft(source string, server Server, tools map[string]string) (thv1.Recipe, error) {
	selected, err := selectOCIRecipePackage(server.Packages)
	if err != nil {
		return thv1.Recipe{}, err
	}
	args, err := runtimeDefaults(selected)
	if err != nil {
		return thv1.Recipe{}, err
	}
	out := thv1.Recipe{Registry: source, Name: server.Name, Version: server.Version,
		Description: server.Description, Packaging: thv1.RecipePackaging{Kind: "oci", Image: selected.Identifier}, Transport: "stdio",
		Launch:    thv1.RecipeLaunch{Argv: append([]string{selected.RuntimeHint}, args...), Hosts: registryHosts(server.Meta)},
		Inventory: thv1.RecipeInventory{Tools: tools}}
	if fields := thv1.RecipeFields(recipeSecretFields(selected)); len(fields) > 0 {
		out.Requirements = []thv1.RecipeRequirement{{ID: "catalog", Fields: fields}}
	}
	out.Digest = Digest(out)
	return out, nil
}

func selectOCIRecipePackage(packages []registryPkg) (*registryPkg, error) {
	var selected *registryPkg
	for i := range packages {
		p := &packages[i]
		if p.RegistryType != "oci" || p.Transport.Type != "stdio" {
			continue
		}
		if selected != nil {
			return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("field", "packages") //nolint:wrapcheck // shared error form
		}
		selected = p
	}
	if selected == nil || !imageDigestPin.MatchString(selected.Identifier) || !path.IsAbs(selected.RuntimeHint) {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("field", "oci") //nolint:wrapcheck // shared error form
	}
	return selected, nil
}

func recipeSecretFields(p *registryPkg) []string {
	out := []string{}
	for _, env := range p.Environment {
		if env.IsSecret && env.Name != "" {
			out = append(out, env.Name)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func runtimeDefaults(p *registryPkg) ([]string, error) {
	out := make([]string, 0, len(p.RuntimeArgs))
	for _, arg := range p.RuntimeArgs {
		if arg.IsSecret {
			return nil, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
		}
		if arg.Default != "" {
			out = append(out, arg.Default)
		}
	}
	return out, nil
}

func registryHosts(meta map[string]any) []string {
	hosts := outboundHosts(meta)
	for _, entry := range meta {
		if child, ok := entry.(map[string]any); ok {
			hosts = append(hosts, registryHosts(child)...)
		}
	}
	slices.Sort(hosts)
	return slices.Compact(hosts)
}

func outboundHosts(m map[string]any) []string {
	permissions, ok := m["permissions"].(map[string]any)
	if !ok {
		return nil
	}
	network, ok := permissions["network"].(map[string]any)
	if !ok {
		return nil
	}
	outbound, ok := network["outbound"].(map[string]any)
	if !ok {
		return nil
	}
	list, ok := outbound["allow_host"].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		if host, ok := item.(string); ok {
			out = append(out, host)
		}
	}
	return out
}

func Digest(r thv1.Recipe) string {
	copy := r
	copy.Digest = ""
	raw, err := json.Marshal(copy)
	if err != nil {
		panic("recipe digest: " + err.Error())
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
