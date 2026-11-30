package svc

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"gopkg.in/yaml.v3"
)

type registryDocument struct {
	Servers []json.RawMessage `json:"servers"`
}

type registryEnvelope struct {
	Server registryServer `json:"server"`
}

type registryServer struct {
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
		Default string `json:"default"`
	} `json:"runtimeArguments"`
	Transport struct {
		Type string `json:"type"`
	} `json:"transport"`
	Environment []struct {
		Name     string `json:"name"`
		IsSecret bool   `json:"isSecret"`
	} `json:"environmentVariables"`
}

func readRegistry(source string) ([]registryServer, error) {
	file := "platform/registries/" + source + ".registry"
	data, err := platformFS.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("registry fixture %s: %w", source, err)
	}
	var doc registryDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("registry fixture %s parse: %w", source, err)
	}
	out := make([]registryServer, 0, len(doc.Servers))
	for _, raw := range doc.Servers {
		var envelope registryEnvelope
		if err := json.Unmarshal(raw, &envelope); err == nil && envelope.Server.Name != "" {
			out = append(out, envelope.Server)
			continue
		}
		var direct registryServer
		if err := json.Unmarshal(raw, &direct); err == nil && direct.Name != "" {
			out = append(out, direct)
		}
	}
	return out, nil
}

type recipeRef struct {
	registry, name, version string
}

func parseRecipeRef(raw string) (recipeRef, error) {
	head, version, ok := strings.Cut(raw, "@")
	registry, name, ok2 := strings.Cut(head, ":")
	if !ok || !ok2 || registry == "" || name == "" || version == "" || strings.Contains(version, "@") {
		return recipeRef{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("field", "recipe") //nolint:wrapcheck // shared error form
	}
	return recipeRef{registry: registry, name: name, version: version}, nil
}

func recipeKey(r thv1.Recipe) string {
	return r.Registry + ":" + r.Name + "@" + r.Version
}

func registryRecord(source, name, version string) (registryServer, error) {
	servers, err := readRegistry(source)
	if err != nil {
		return registryServer{}, err
	}
	for _, server := range servers {
		if server.Name == name && server.Version == version {
			return server, nil
		}
	}
	return registryServer{}, herrors.New(herrors.CodeNotFound, "err.not-found").With("kind", "recipe") //nolint:wrapcheck // shared error form
}

var imageDigestPin = regexp.MustCompile(`^[a-z0-9]+([.-][a-z0-9]+)*(:[0-9]+)?(/[a-z0-9]+([._-]+[a-z0-9]+)*)+@sha256:[0-9a-f]{64}$`)

// draftRecipe derives the launch data from the structured record only. Every
// collection that affects the digest is sorted before encoding.
func draftRecipe(source string, server registryServer) (thv1.Recipe, error) {
	selected, err := selectOCIRecipePackage(server.Packages)
	if err != nil {
		return thv1.Recipe{}, err
	}
	meta := registryMeta(server.Meta)
	tools, err := reviewedRecipeTools(recipeRef{registry: source, name: server.Name, version: server.Version}, meta.tools)
	if err != nil {
		return thv1.Recipe{}, err
	}
	out := thv1.Recipe{Registry: source, Name: server.Name, Version: server.Version,
		Description: server.Description, Image: selected.Identifier, Executor: "mcp",
		Argv:  append([]string{selected.RuntimeHint}, runtimeDefaults(selected)...),
		Tools: tools, Hosts: meta.hosts, SecretFields: recipeSecretFields(selected)}
	out.Digest = recipeDigest(out)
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

func reviewedRecipeTools(ref recipeRef, names []string) (map[string]string, error) {
	data, err := platformFS.ReadFile("platform/registry-tools.yaml")
	if err != nil {
		return nil, fmt.Errorf("read tool grants: %w", err)
	}
	var reviews map[string]map[string]string
	if err := yaml.Unmarshal(data, &reviews); err != nil {
		return nil, fmt.Errorf("parse tool grants: %w", err)
	}
	out := reviews[ref.registry+":"+ref.name+"@"+ref.version]
	if len(out) == 0 || len(out) != len(names) {
		return nil, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	for _, name := range names {
		if out[name] == "" {
			return nil, herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
	}
	return out, nil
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

func runtimeDefaults(p *registryPkg) []string {
	out := make([]string, 0, len(p.RuntimeArgs))
	for _, arg := range p.RuntimeArgs {
		if arg.Default != "" {
			out = append(out, arg.Default)
		}
	}
	return out
}

type registryFacts struct {
	tools []string
	hosts []string
}

func registryMeta(meta map[string]any) registryFacts {
	c := &metaCollector{seenTools: map[string]bool{}}
	c.walk(meta)
	slices.Sort(c.out.tools)
	slices.Sort(c.out.hosts)
	c.out.hosts = slices.Compact(c.out.hosts)
	return c.out
}

type metaCollector struct {
	out       registryFacts
	seenTools map[string]bool
}

func (c *metaCollector) walk(v any) {
	m, ok := v.(map[string]any)
	if !ok {
		return
	}
	c.readTools(m)
	c.readHosts(m)
	for _, key := range slices.Sorted(maps.Keys(m)) {
		c.walk(m[key])
	}
}

func (c *metaCollector) readTools(m map[string]any) {
	list, ok := m["tools"].([]any)
	if !ok {
		return
	}
	for _, item := range list {
		name, ok := item.(string)
		if ok && !c.seenTools[name] {
			c.seenTools[name] = true
			c.out.tools = append(c.out.tools, name)
		}
	}
}

func (c *metaCollector) readHosts(m map[string]any) {
	c.out.hosts = append(c.out.hosts, outboundHosts(m)...)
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

func recipeDigest(r thv1.Recipe) string {
	copy := r
	copy.Digest = ""
	raw, err := json.Marshal(copy)
	if err != nil {
		panic("recipe digest: " + err.Error())
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

type operatorRecipeFile struct {
	Recipes []thv1.Recipe `yaml:"recipes"`
}

func operatorCatalog() ([]thv1.Recipe, error) {
	data, err := platformFS.ReadFile("platform/operator-recipes.yaml")
	if err != nil {
		return nil, fmt.Errorf("operator recipe catalog: %w", err)
	}
	var doc operatorRecipeFile
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("operator recipe catalog parse: %w", err)
	}
	for i := range doc.Recipes {
		doc.Recipes[i].Digest = recipeDigest(doc.Recipes[i])
	}
	return doc.Recipes, nil
}

// SeedOperatorRecipes installs the bundled approved recipes in the catalog.
func SeedOperatorRecipes(ctx context.Context, db *sql.DB) error {
	recipes, err := operatorCatalog()
	if err != nil {
		return err
	}
	for _, recipe := range recipes {
		if err := putRecipe(ctx, db, recipe); err != nil {
			return err
		}
	}
	return nil
}

func putRecipe(ctx context.Context, db *sql.DB, r thv1.Recipe) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("recipe encode: %w", err)
	}
	result, err := db.ExecContext(ctx, `INSERT INTO recipe_catalog(registry,name,version,digest,recipe)
		VALUES($1,$2,$3,$4,$5) ON CONFLICT(registry,name,version) DO UPDATE
		SET digest=recipe_catalog.digest WHERE recipe_catalog.digest=excluded.digest`,
		r.Registry, r.Name, r.Version, r.Digest, raw)
	if err != nil {
		return fmt.Errorf("recipe import store: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("recipe import result: %w", err)
	}
	if count == 0 {
		return herrors.New(herrors.CodeConflict, "err.stale")
	}
	return nil
}

func loadRecipe(ctx context.Context, db *sql.DB, key string) (thv1.Recipe, error) {
	ref, err := parseRecipeRef(key)
	if err != nil {
		return thv1.Recipe{}, err
	}
	var raw []byte
	err = db.QueryRowContext(ctx, `SELECT recipe FROM recipe_catalog WHERE registry=$1 AND name=$2 AND version=$3`,
		ref.registry, ref.name, ref.version).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return thv1.Recipe{}, herrors.New(herrors.CodeNotFound, "err.not-found").With("kind", "recipe") //nolint:wrapcheck // shared error form
	}
	if err != nil {
		return thv1.Recipe{}, fmt.Errorf("read recipe: %w", err)
	}
	var out thv1.Recipe
	if err := json.Unmarshal(raw, &out); err != nil {
		return thv1.Recipe{}, fmt.Errorf("recipe decode: %w", err)
	}
	return out, nil
}

func installedRecipes(ctx context.Context, db *sql.DB) ([]thv1.Recipe, error) {
	rows, err := db.QueryContext(ctx, "SELECT recipe FROM recipe_catalog")
	if err != nil {
		return nil, fmt.Errorf("list installed recipes: %w", err)
	}
	defer rows.Close() //nolint:errcheck // read-only rows
	var out []thv1.Recipe
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("read installed recipe: %w", err)
		}
		var recipe thv1.Recipe
		if err := json.Unmarshal(raw, &recipe); err != nil {
			return nil, fmt.Errorf("decode installed recipe: %w", err)
		}
		out = append(out, recipe)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list installed recipes: %w", err)
	}
	return out, nil
}
