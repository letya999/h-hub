package reference

import (
	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

// Recipes are the acceptance connector recipes. The platform ships no
// connector recipe of its own, so a stand receives these the way any operator
// receives one: as a recipe artifact through the service API. Keeping them as
// values rather than files lets the compiler check them against the contract.
func Recipes() map[string]thv1.Recipe {
	out := map[string]thv1.Recipe{
		"local-gitlab": gitlabCLIRecipe(),
		"reference-time": stdioRecipe(stdioRecipeSpec{name: "reference-time", version: "2026.7.10",
			description: "Read the time in an IANA timezone.", image: timeImage, inventory: timeInventory,
			argv: []string{"/opt/uv-tools/bin/mcp-server-time"}, tools: map[string]string{"get_current_time": "tools.use"}, readOnly: []string{"get_current_time"}}),
		"reference-filesystem": stdioRecipe(stdioRecipeSpec{name: "reference-filesystem", version: "0.6.2",
			description: "Write a file in the space workspace.", image: filesImage, inventory: filesInventory,
			argv:  []string{"/usr/local/bin/node", "/app/dist/index.js", "/workspace/files"},
			tools: map[string]string{"write_file": "workspace.write"}}),
		"reference-memory": stdioRecipe(stdioRecipeSpec{name: "reference-memory", version: "2025.4.25",
			description: "Record an entity in a workspace graph file.", image: memoryImage, inventory: memoryInventory,
			argv:  []string{"/usr/bin/env", "MEMORY_FILE_PATH=/workspace/files/reference-memory.jsonl", "/usr/local/bin/node", "/app/dist/index.js"},
			tools: map[string]string{"create_entities": "workspace.write"}}),
		"mock-form-basic":  brandedBasicRecipe(),
		"mock-form-bearer": unbrandedBearerRecipe(),
	}
	for name, recipe := range out {
		recipe.Digest = recipe.ContentDigest()
		out[name] = recipe
	}
	return out
}

const (
	timeImage       = "ghcr.io/stacklok/dockyard/uvx/mcp-server-time@sha256:5cca77dec3fefbacad35e3008ab1660f8725ef246213afb24231504fc73c999d"
	timeInventory   = "02684665760fb06e678636be87e89363acb94948b37d861edd8caea130bf6cab"
	filesImage      = "docker.io/mcp/filesystem@sha256:35fcf0217ca0d5bf7b0a5bd68fb3b89e08174676c0e0b4f431604512cf7b3f67"
	filesInventory  = "a6a2eb6b486a198d43f5322d0f61257f0d506164227669732921e06bab6743a2"
	memoryImage     = "docker.io/mcp/memory@sha256:db0c2db07a44b6797eba7a832b1bda142ffc899588aae82c92780cbb2252407f"
	memoryInventory = "8f8070fe124339b23ac72a61bd71f60ad7b8509bd5a28bbefe0621d3dcda1d37"
	basicEndpoint   = "https://mock-form-basic.mcp.hhub.invalid/mcp"
)

type stdioRecipeSpec struct {
	name        string
	version     string
	description string
	image       string
	inventory   string
	argv        []string
	tools       map[string]string
	readOnly    []string
}

func stdioRecipe(spec stdioRecipeSpec) thv1.Recipe {
	return thv1.Recipe{Registry: "operator", Name: spec.name, Version: spec.version, Description: spec.description,
		Packaging: thv1.RecipePackaging{Kind: "oci", Image: spec.image},
		Transport: "stdio",
		Launch:    thv1.RecipeLaunch{Argv: spec.argv},
		Inventory: thv1.RecipeInventory{Digest: spec.inventory, Tools: spec.tools, ReadOnly: spec.readOnly}}
}

func gitlabCLIRecipe() thv1.Recipe {
	return thv1.Recipe{Registry: "operator", Name: "local-gitlab", Version: "1",
		Description: "Check the local GitLab CLI credential without network access.",
		Packaging:   thv1.RecipePackaging{Kind: "oci", Image: "registry.gitlab.com/gitlab-org/cli@sha256:be54f6c2f4848f49841b9cd6172b9c2fb571b7bd95d47431e05cf9936e2e84cc"},
		Transport:   "adapter:cli",
		Launch:      thv1.RecipeLaunch{Argv: []string{"/usr/bin/glab", "config", "get", "token", "--host", "localhost"}},
		Inventory:   thv1.RecipeInventory{Tools: map[string]string{"gitlab_credential_check": "gitlab.read"}, ReadOnly: []string{"gitlab_credential_check"}},
		Requirements: []thv1.RecipeRequirement{{ID: "builtin-cli",
			Fields: []cv1.FormField{{ID: "GITLAB_TOKEN", Kind: "text", Required: true, Sensitive: true, Max: 2048,
				Label: cv1.CredentialFieldLabel("GITLAB_TOKEN")}},
			Builtin: "cred://builtin/platform/cli-gitlab"}}}
}

// unbrandedBearerRecipe carries no provider evidence at all, so the form must
// require the paired recipient confirmation before any submission is accepted.
func unbrandedBearerRecipe() thv1.Recipe {
	endpoint := "https://mock-form-proof.mcp.hhub.invalid/mcp"
	access := &ev1.ConnectorAccess{
		ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: endpoint},
		ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "api_key"}},
		Verification: &ev1.ConnectorVerification{Path: "/permission", AccountKey: "account",
			PermissionKey: "permission", Permission: "fixture.read"},
		FieldText: map[string]ev1.ConnectorFieldText{"api_key": {
			Label: cv1.FormText{EN: "Read-only API key", RU: "Ключ API только для чтения"},
			Help: cv1.FormText{EN: "Paste the key issued for this read-only connection",
				RU: "Вставьте ключ, выданный для подключения с правом чтения"}}},
	}
	return thv1.Recipe{Registry: "remote", Name: "d4b1776c4b68c8be4f648e4ba1e240afc3b1a2ecbf2c183ba170a147e2905aa9",
		Version: "1", Source: endpoint,
		Packaging:    thv1.RecipePackaging{Kind: "remote", Endpoint: endpoint},
		Transport:    "streamable-http",
		Inventory:    thv1.RecipeInventory{Tools: map[string]string{"verified_value": "tools.use"}, ReadOnly: []string{"verified_value"}},
		Requirements: []thv1.RecipeRequirement{thv1.HTTPRequirement(access, "")}}
}

// brandedBasicRecipe names a provider whose reviewed domains exclude the mock
// peer, so the form must ask the user to confirm an unfamiliar recipient.
func brandedBasicRecipe() thv1.Recipe {
	access := &ev1.ConnectorAccess{
		ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: basicEndpoint},
		ConnectorApplication: ev1.ConnectorApplication{Basic: &ev1.ConnectorBasic{Username: "username", Password: "password"}},
		Provider:             &ev1.ConnectorProvider{Name: "GitHub", Hosts: []string{"api.github.com"}},
		Verification: &ev1.ConnectorVerification{Path: "/permission", AccountKey: "account",
			PermissionKey: "permission", Permission: "fixture.read"},
		FieldText: map[string]ev1.ConnectorFieldText{"username": {
			Label: cv1.FormText{EN: "Marketplace login", RU: "Логин маркетплейса"},
			Help: cv1.FormText{EN: "Use the login for this read-only connection",
				RU: "Укажите логин для подключения с правом чтения"}}},
	}
	return thv1.Recipe{Registry: "remote", Name: "c1d078a429c4c2b6b8d44fcbad22724c263a33767bc5b2249ba02b27d84e6738",
		Version: "1", Source: basicEndpoint,
		Packaging:    thv1.RecipePackaging{Kind: "remote", Endpoint: basicEndpoint},
		Transport:    "streamable-http",
		Inventory:    thv1.RecipeInventory{Tools: map[string]string{"verified_value": "tools.use"}, ReadOnly: []string{"verified_value"}},
		Requirements: []thv1.RecipeRequirement{thv1.HTTPRequirement(access, "")}}
}
