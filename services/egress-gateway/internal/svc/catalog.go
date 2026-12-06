package svc

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/secretscan"
)

var (
	registryEntry = regexp.MustCompile(`^/v0\.1/servers/[a-zA-Z0-9._-]+%2[fF][a-zA-Z0-9._-]+/versions/[a-zA-Z0-9._+-]{1,80}$`)
	toolhiveEntry = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	recordName    = regexp.MustCompile(`^[a-zA-Z0-9._-]+/[a-zA-Z0-9._-]+$`)
	recordVersion = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._+-]{0,79}$`)
)

const toolhiveRepo = "stacklok/toolhive-catalog/"
const toolhiveRawBranch = "https://raw.githubusercontent.com/" + toolhiveRepo + "main/"
const toolhiveRawRoot = toolhiveRawBranch + "registries/"
const toolhiveRaw = toolhiveRawRoot + "toolhive/servers/"
const toolhiveWeb = "https://github.com/" + toolhiveRepo

func catalogEntry(raw string) (string, string, error) {
	u, err := publicURL(raw)
	if err != nil {
		return "", "", fmt.Errorf("invalid catalog URL")
	}
	if u.Host == "registry.modelcontextprotocol.io" {
		if endpoint, ok := officialRegistryLink(u); ok {
			return "mcp", endpoint, nil
		}
		return "", "", fmt.Errorf("an exact MCP Registry entry is required")
	}
	if smitheryHost(u.Host) {
		endpoint, err := smitheryLink(u)
		return "smithery", endpoint, err
	}
	if u.RawQuery != "" || u.ForceQuery {
		return "", "", fmt.Errorf("invalid catalog URL")
	}
	if u.Host == "hub.docker.com" {
		entry, err := dockerCatalogLink(u.EscapedPath())
		return "docker", entry, err
	}
	return toolhiveURL(raw)
}

func officialRegistryLink(u *url.URL) (string, bool) {
	if registryEntry.MatchString(u.RequestURI()) {
		return u.String(), true
	}
	query, err := url.ParseQuery(u.RawQuery)
	names := query["q"]
	if err != nil || strings.TrimSuffix(u.EscapedPath(), "/") != "" || len(query) != 1 || len(names) != 1 || len(names[0]) > 180 ||
		!recordName.MatchString(names[0]) {
		return "", false
	}
	return registryVersionURL(names[0], "latest"), true
}

func toolhiveURL(raw string) (string, string, error) {
	for _, prefix := range []string{toolhiveRawRoot, toolhiveWeb + "blob/main/registries/", toolhiveWeb + "tree/main/registries/"} {
		rest, ok := strings.CutPrefix(raw, prefix)
		if !ok {
			continue
		}
		registry, entry, _ := strings.Cut(rest, "/servers/")
		if prefix == toolhiveWeb+"tree/main/registries/" {
			entry = strings.TrimSuffix(entry, "/") + "/server.json"
		}
		slug, file := strings.CutSuffix(entry, "/server.json")
		if (registry == "toolhive" || registry == "official") && file && toolhiveEntry.MatchString(slug) {
			return "toolhive", toolhiveRawRoot + registry + "/servers/" + slug + "/server.json", nil
		}
	}
	return "", "", fmt.Errorf("unrecognized catalog entry")
}

type catalogServer struct {
	secretRemoved bool
	Name, Version string
	Packages      []catalogPackage
	Remotes       []catalogRemoteEntry
	Repository    struct{ URL string }
	Meta          struct {
		Publisher struct {
			ToolHive map[string]toolhiveReview `json:"io.github.stacklok"`
		} `json:"io.modelcontextprotocol.registry/publisher-provided"`
	} `json:"_meta"`
}

type toolhiveReview struct {
	Tools       []string
	Status      string
	Permissions struct {
		Network struct {
			Outbound struct {
				InsecureAllowAll bool     `json:"insecure_allow_all"`
				AllowHost        []string `json:"allow_host"`
				AllowPort        []int    `json:"allow_port"`
			}
		}
	}
}

var outboundHost = regexp.MustCompile(`^\.?[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

func (r toolhiveReview) outboundHosts() ([]string, bool) {
	out := r.Permissions.Network.Outbound
	ports := out.AllowPort
	if len(ports) == 0 {
		ports = []int{443}
	}
	if out.InsecureAllowAll || len(out.AllowHost) > 16 || len(ports) > 8 || len(out.AllowHost)*len(ports) > 32 ||
		slices.ContainsFunc(ports, func(port int) bool { return port < 1 || port > 65535 }) {
		return nil, false
	}
	hosts := make([]string, 0, len(out.AllowHost)*len(ports))
	for _, host := range out.AllowHost {
		if len(host) > 253 || !outboundHost.MatchString(host) {
			return nil, false
		}
		for _, port := range ports {
			hosts = append(hosts, fmt.Sprintf("%s:%d", host, port))
		}
	}
	return hosts, true
}

type catalogPackage struct {
	RegistryType, Identifier, RegistryBaseURL, RuntimeHint   string
	Transport                                                struct{ Type string }
	RuntimeArguments, PackageArguments, EnvironmentVariables []catalogInput
}

type catalogInput struct {
	Name, Description, Format string
	IsSecret, IsRequired      bool
	Default, Value            *string
	Choices                   []string
}

func (in catalogInput) fact(source, property string) ev1.CatalogFact {
	description := strings.TrimSpace(in.Description[:min(len(in.Description), 384)])
	if !utf8.ValidString(description) {
		description = strings.ToValidUTF8(description, "")
	}
	out := ev1.CatalogFact{Name: in.Name, Role: "config", Property: property, Source: source,
		Description: description, Format: in.Format, Default: in.Default, Choices: in.Choices, Required: in.IsRequired}
	switch {
	case in.IsSecret:
		out.Role, out.Default, out.Choices = "secret", nil, nil
	case in.Value != nil:
		out.Role, out.Default = "constant", in.Value
	}
	if secretscan.Contains(out.Description) {
		out.Description = ""
	}
	if out.Default != nil && secretscan.Contains(*out.Default) {
		out.Role, out.Default = "secret", nil
	}
	out.Choices = slices.DeleteFunc(slices.Clone(out.Choices), secretscan.Contains)
	return out
}

func (c CatalogRecipes) readCatalog(ctx context.Context, r ev1.CatalogReq) (ev1.CatalogRecord, error) {
	if r.Query != "" {
		return c.searchCatalog(ctx, r)
	}
	r.URL = cmp.Or(githubPackageOCI(r.URL), dockerHubImage(r.URL), r.URL)
	if repository, revision := ev1.GitSourceLink(r.URL); repository != "" && r.Source+r.Auth+r.Endpoint == "" {
		return c.readGitReference(ctx, gitPublication{repo: repository, revision: revision, fetch: downloadGitArtifact, resolve: resolvePublicImage})
	}
	if r.Source != "" {
		if r.Auth+r.Endpoint != "" {
			return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		return c.readCatalogOCI(ctx, r)
	}
	if r.Auth+r.Endpoint == "" && ev1.CatalogOCIAddress(r.URL) {
		image, err := resolvePublicImage(ctx, r.URL)
		if err != nil {
			return ev1.CatalogRecord{}, imageResolutionError(err)
		}
		return c.discoverResolvedOCI(ctx, image)
	}
	return c.readPublishedCatalog(ctx, r)
}

func (c CatalogRecipes) readPublishedCatalog(ctx context.Context, r ev1.CatalogReq) (ev1.CatalogRecord, error) {
	if !slices.Contains([]string{"", "basic", "bearer"}, r.Auth) {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	source, endpoint, err := catalogEntry(r.URL)
	if err != nil {
		if source == "docker" {
			return ev1.CatalogRecord{}, herrors.Wrap(herrors.CodeInvalid, "err.connector-source", err)
		}
		if r.Endpoint != "" {
			return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		return directRemote(r.URL, r.Auth)
	}
	var record ev1.CatalogRecord
	if source == "docker" {
		record, err = c.readDockerCatalog(ctx, endpoint, r.Endpoint)
	} else {
		record, err = c.fetchCatalogEntry(ctx, source, endpoint, r.Endpoint)
	}
	if err != nil || r.Auth == "" || len(record.Endpoints) > 0 {
		return record, err
	}
	return catalogCredential(record, r.Auth)
}

func (c CatalogRecipes) fetchCatalogEntry(ctx context.Context, source, endpoint, choice string) (ev1.CatalogRecord, error) {
	raw, err := readConfiguredCatalog(ctx, c.Sources, source, endpoint, maxResponse)
	if err != nil {
		if source == "smithery" && errors.Is(err, upstreamStatus(http.StatusNotFound)) {
			return ev1.CatalogRecord{}, herrors.New(herrors.CodeNotFound, "err.smithery-endpoint")
		}
		return ev1.CatalogRecord{}, herrors.Wrap(herrors.CodeUnavailable, "err.unavailable", err)
	}
	return parseCatalog(source, endpoint, raw, choice)
}

func (c CatalogRecipes) readCatalogOCI(ctx context.Context, r ev1.CatalogReq) (ev1.CatalogRecord, error) {
	if _, err := imageReference(r.URL); err != nil {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	record, err := c.readPublishedCatalog(ctx, ev1.CatalogReq{URL: r.Source})
	if err != nil {
		return ev1.CatalogRecord{}, err
	}
	return matchCatalogImage(ctx, record, r.URL, resolveImage)
}

func parseCatalog(source, endpoint string, raw []byte, choice string) (ev1.CatalogRecord, error) {
	if source == "smithery" {
		record, err := parseSmitheryCatalog(endpoint, raw)
		if err == nil && choice != "" && choice != record.RemoteURL {
			return ev1.CatalogRecord{Provenance: record.Provenance, Endpoints: []string{record.RemoteURL}}, nil
		}
		return record, err
	}
	record, err := decodeCatalog(source, endpoint, raw)
	if err != nil {
		return ev1.CatalogRecord{}, herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err)
	}
	if source == "mcp" && strings.HasSuffix(endpoint, "/versions/latest") {
		endpoint = registryVersionURL(record.Name, record.Version)
	}
	return catalogRecord(source, endpoint, record, choice)
}

func catalogRecord(source, endpoint string, record catalogServer, choice string) (ev1.CatalogRecord, error) {
	publisher, _, _ := strings.Cut(record.Name, "/")
	out := ev1.CatalogRecord{Source: source, Name: record.Name, Version: record.Version, Provenance: endpoint, Publisher: publisher, SecretRemoved: record.secretRemoved}
	out.Repository = catalogRepository(record.Repository.URL)
	if choice != "" {
		return catalogRemote(out, record.Remotes, choice)
	}
	pkg, err := offlinePackage(record.Packages)
	if err != nil {
		return ev1.CatalogRecord{}, err
	}
	if pkg == nil {
		return catalogRemote(out, record.Remotes, "")
	}
	review := record.Meta.Publisher.ToolHive[pkg.Identifier]
	hosts, ok := review.outboundHosts()
	if !ok || len(review.Tools) > 32 || !slices.Contains([]string{"", "Active"}, review.Status) {
		return ev1.CatalogRecord{}, connectorNeedsReview("network")
	}
	out.Hosts = hosts
	if source == "toolhive" {
		out.Tools = slices.Clone(review.Tools)
	}
	out.Configuration, err = pkg.configFacts(endpoint)
	if err != nil {
		return ev1.CatalogRecord{}, err
	}
	out.Image, err = pkg.image()
	return out, err
}

func offlinePackage(packages []catalogPackage) (*catalogPackage, error) {
	var selected *catalogPackage
	for i := range packages {
		pkg := &packages[i]
		if !pkg.stdioOCI() {
			continue
		}
		if selected != nil {
			return nil, connectorNeedsReview("packaging")
		}
		if !slices.Contains([]string{"", "docker"}, pkg.RuntimeHint) || pkg.Identifier == "" {
			return nil, connectorNeedsReview("packaging")
		}
		selected = pkg
	}
	return selected, nil
}

func (p catalogPackage) image() (string, error) {
	first, _, explicit := strings.Cut(p.Identifier, "/")
	if explicit && strings.Contains(first, ".") {
		return p.Identifier, nil
	}
	registry := strings.TrimSuffix(p.RegistryBaseURL, "/")
	if slices.Contains([]string{"", "https://registry-1.docker.io"}, registry) {
		registry = "https://docker.io"
	}
	host, https := strings.CutPrefix(registry, "https://")
	ref := host + "/" + p.Identifier
	if !https || !ev1.CatalogOCIAddress(ref) {
		return "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return ref, nil
}

func (p catalogPackage) stdioOCI() bool {
	return p.RegistryType == "oci" && p.Transport.Type == "stdio"
}

func (p catalogPackage) configFacts(source string) ([]ev1.CatalogFact, error) {
	var out []ev1.CatalogFact
	for _, field := range []struct {
		key    string
		values []catalogInput
	}{
		{"runtimeArguments", p.RuntimeArguments}, {"packageArguments", p.PackageArguments}, {"environmentVariables", p.EnvironmentVariables},
	} {
		for _, in := range field.values {
			name := strings.TrimLeft(in.Name, "-")
			if field.key == "environmentVariables" {
				if !wv1.ValidMCPEnvironment([]string{in.Name}, "") {
					return nil, connectorNeedsReview(field.key)
				}
			} else if !toolhiveEntry.MatchString(name) && !wv1.ValidEnvName(name) {
				return nil, connectorNeedsReview(field.key)
			}
			if problem := checkCatalogInput(in, out, field.key); problem {
				return nil, connectorNeedsReview(field.key)
			}
			out = append(out, in.fact(source, field.key))
		}
	}
	return out, nil
}

func checkCatalogInput(in catalogInput, previous []ev1.CatalogFact, property string) bool {
	return len(previous) >= 64 || len(in.Format) > 64 || len(in.Choices) > 32 ||
		slices.ContainsFunc(previous, func(f ev1.CatalogFact) bool { return f.Property == property && f.Name == in.Name })
}

func validCatalogIdentity(s catalogServer) bool {
	return len(s.Name) <= 180 && recordName.MatchString(s.Name) && recordVersion.MatchString(s.Version)
}

func decodeCatalog(source, endpoint string, raw []byte) (catalogServer, error) {
	var record catalogServer
	var err error
	if source == "mcp" {
		record, err = decodeMCPRegistry(endpoint, raw)
	} else {
		err = json.Unmarshal(raw, &record)
	}
	if err != nil {
		return record, fmt.Errorf("decode catalog entry: %w", err)
	}
	if !validCatalogIdentity(record) {
		return record, fmt.Errorf("invalid catalog name or version")
	}
	return record, nil
}

type registryVersion struct {
	Server catalogServer
	Meta   struct {
		Official struct {
			Status   string
			IsLatest bool
		} `json:"io.modelcontextprotocol.registry/official"`
	} `json:"_meta"`
}

func (s *catalogServer) UnmarshalJSON(raw []byte) error {
	var fields any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&fields); err != nil {
		return fmt.Errorf("decode published metadata: %w", err)
	}
	cleanCatalogValue(fields, &s.secretRemoved)
	raw, err := json.Marshal(fields)
	if err != nil {
		return fmt.Errorf("encode cleaned metadata: %w", err)
	}
	type wire catalogServer
	return json.Unmarshal(raw, (*wire)(s)) //nolint:wrapcheck // the catalog parser labels the error
}

func cleanCatalogValue(value any, removed *bool) any {
	switch v := value.(type) {
	case map[string]any:
		for key, field := range v {
			if secretscan.Contains(key) || v["isSecret"] == true && secretCatalogLeaf(key, field) {
				delete(v, key)
				*removed = true
				continue
			}
			v[key] = cleanCatalogValue(field, removed)
		}
	case []any:
		for i, field := range v {
			v[i] = cleanCatalogValue(field, removed)
		}
	case string:
		if !catalogTemplate.MatchString(v) && secretscan.Contains(v) {
			*removed = true
			return ""
		}
	}
	return value
}

var catalogTemplate = regexp.MustCompile(`^(?:Bearer )?\{[A-Za-z0-9_.-]{1,80}\}$`)

func secretCatalogLeaf(key string, field any) bool {
	return key == "default" || key == "value" && !catalogTemplate.MatchString(fmt.Sprint(field))
}

func decodeMCPRegistry(endpoint string, raw []byte) (catalogServer, error) {
	var envelope registryVersion
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope.Meta.Official.Status != "active" {
		return envelope.Server, fmt.Errorf("invalid or inactive MCP Registry entry")
	}
	parts := strings.Split(endpoint, "/")
	name := strings.NewReplacer("%2F", "/", "%2f", "/").Replace(parts[len(parts)-3])
	version := parts[len(parts)-1]
	if envelope.Server.Name != name || version != "latest" && envelope.Server.Version != version {
		return envelope.Server, fmt.Errorf("MCP Registry entry does not match the requested version")
	}
	return envelope.Server, nil
}
