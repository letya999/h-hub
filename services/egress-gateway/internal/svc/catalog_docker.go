package svc

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/secretscan"
)

const dockerCatalogRoot = "https://hub.docker.com/mcp/server/"
const catalogIndexLimit = 8 << 20

// shortcut: Docker currently publishes the GitHub link on its overview page; use an artifact field when available.
var dockerOverviewGitHub = regexp.MustCompile(`<a\b[^>]*data-slot="external-link"[^>]*href="(https://github\.com/[^"?#]+)"[^>]*>\s*<svg\b[^>]*data-testid="GithubIcon"`)

var dockerCatalogPath = regexp.MustCompile(`^/mcp/server/([a-z0-9]+(?:-[a-z0-9]+)*)(?:/(?:overview|tools|config))?/?$`)
var dockerHubMCPPath = regexp.MustCompile(`^/r/mcp/([a-z0-9]+(?:-[a-z0-9]+)*)/?$`)

func dockerCatalogLink(path string) (string, error) {
	match := dockerCatalogPath.FindStringSubmatch(path)
	if match == nil {
		match = dockerHubMCPPath.FindStringSubmatch(path)
	}
	if match == nil || len(match[1]) > 80 {
		return "", fmt.Errorf("an exact Docker MCP catalog entry is required")
	}
	return dockerCatalogRoot + match[1] + "/overview", nil
}

func (c CatalogRecipes) readDockerCatalog(ctx context.Context, source, choice string) (ev1.CatalogRecord, error) {
	raw, err := loadDockerCatalog(ctx, c.Sources.DockerArtifact)
	if err != nil {
		return ev1.CatalogRecord{}, herrors.Wrap(herrors.CodeUnavailable, "err.unavailable", err)
	}
	record, err := parseDockerCatalog(source, raw, choice)
	if err == nil && record.Repository == nil {
		record.Repository = dockerOverviewRepository(ctx, source)
	}
	return record, err
}

func dockerOverviewRepository(ctx context.Context, source string) *ev1.CatalogRevision {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	page, err := download(ctx, publicClient(), source, nil)
	if err != nil {
		return nil
	}
	return parseDockerOverviewRepository(page)
}

func parseDockerOverviewRepository(page []byte) *ev1.CatalogRevision {
	var found *ev1.CatalogRevision
	for _, match := range dockerOverviewGitHub.FindAllSubmatch(page, 10) {
		repo := catalogRepository(string(match[1]))
		if repo == nil {
			continue
		}
		if found != nil && *repo != *found {
			return nil
		}
		found = repo
	}
	return found
}

func (c CatalogRecipes) discoverDockerOCI(ctx context.Context, image inspectedImage) (ev1.CatalogRecord, error) {
	name, ok := strings.CutPrefix(image.requested.host+"/"+image.requested.name, "docker.io/mcp/")
	if !ok || !toolhiveEntry.MatchString(name) {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeNotFound, "err.connector-source")
	}
	record, err := c.readDockerCatalog(ctx, dockerCatalogRoot+name+"/overview", "")
	if err != nil {
		return record, err
	}
	if record.Image == "" {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeNotFound, "err.connector-source")
	}
	record, err = matchCatalogPin(ctx, record, image.Reference, resolveImage)
	if herrors.CodeOf(err) == herrors.CodeConflict {
		err = herrors.New(herrors.CodeNotFound, "err.connector-source")
	}
	return record, err
}

func loadDockerCatalog(ctx context.Context, source string) ([]byte, error) {
	ref, err := imageReference(source)
	if err != nil {
		return nil, fmt.Errorf("invalid installed Docker catalog artifact: %w", err)
	}
	registry := openRegistry(ctx, ref)
	manifest, _, err := registry.manifest(ref.selector)
	if err != nil {
		return nil, err
	}
	if manifest.ArtifactType != "application/vnd.docker.mcp.catalog.v1+json" || len(manifest.Layers) != 1 {
		return nil, fmt.Errorf("invalid Docker catalog artifact")
	}
	layer := manifest.Layers[0]
	if layer.MediaType != "application/json" || layer.Size <= 0 || layer.Size > catalogIndexLimit {
		return nil, fmt.Errorf("invalid Docker catalog layer")
	}
	return registry.blob(layer.Digest, layer.Size)
}

type dockerCatalogEntry struct {
	Type, Image, Endpoint string
	Source                json.RawMessage
	Snapshot              struct {
		Server dockerCatalogServer
		Source json.RawMessage
	}
}

type dockerCatalogServer struct {
	Name, Type, Image, User      string
	LongLived                    bool
	Command, AllowHosts, Volumes []string
	Env, Config                  []json.RawMessage
	OAuth                        json.RawMessage
	Source                       json.RawMessage
	Secrets                      []struct{ Env, Description string }
	Tools                        []struct{ Name string }
	Remote                       struct {
		URL       string
		Transport string `json:"transport_type"`
		Headers   map[string]string
	}
}

type dockerCatalogIndex struct{ Servers []dockerCatalogEntry }

func parseDockerCatalog(source string, raw []byte, choice string) (ev1.CatalogRecord, error) {
	var index dockerCatalogIndex
	if err := json.Unmarshal(raw, &index); err != nil {
		return ev1.CatalogRecord{}, herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err)
	}
	name := strings.TrimSuffix(strings.TrimPrefix(source, dockerCatalogRoot), "/overview")
	var entry *dockerCatalogEntry
	for i := range index.Servers {
		if index.Servers[i].Snapshot.Server.Name != name {
			continue
		}
		if entry != nil {
			return ev1.CatalogRecord{}, connectorNeedsReview("catalog entry")
		}
		entry = &index.Servers[i]
	}
	if entry == nil {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if entry.Type == "remote" {
		return dockerRemoteRecord(source, choice, *entry)
	}
	record, err := dockerImageRecord(source, choice, *entry)
	server := entry.Snapshot.Server
	if err != nil {
		return record, err
	}
	if missing := server.unsupportedLaunchFields(); len(missing) != 0 {
		return ev1.CatalogRecord{}, missingDockerFields(missing)
	}
	if err := server.applyConfiguration(&record); err != nil {
		return ev1.CatalogRecord{}, err
	}
	return record, nil
}

func dockerRemoteRecord(source, choice string, entry dockerCatalogEntry) (ev1.CatalogRecord, error) {
	s := entry.Snapshot.Server
	if s.Type != "remote" || entry.Endpoint != s.Remote.URL {
		return ev1.CatalogRecord{}, connectorNeedsReview("remote endpoint")
	}
	if len(s.Remote.Headers)+len(s.Secrets) > 0 {
		return ev1.CatalogRecord{}, connectorNeedsReview("remote.headers, secrets")
	}
	return catalogRemote(ev1.CatalogRecord{Source: "docker", Name: s.Name, Version: "1", Provenance: source},
		[]catalogRemoteEntry{{Type: s.Remote.Transport, URL: entry.Endpoint}}, choice)
}

func dockerImageRecord(source, choice string, entry dockerCatalogEntry) (ev1.CatalogRecord, error) {
	s := entry.Snapshot.Server
	if choice != "" || entry.Type != "image" || s.Type != "server" {
		return ev1.CatalogRecord{}, connectorUnsupportedProtocol(s.Type)
	}
	if entry.Image != s.Image {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeConflict, "err.connector-pin-mismatch")
	}
	ref := s.Image
	first, _, _ := strings.Cut(ref, "/")
	if !strings.Contains(first, ".") {
		ref = "docker.io/" + ref
	}
	image, err := imageReference(ref)
	if err != nil || !imageDigest.MatchString(image.selector) {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeConflict, "err.connector-pin-mismatch")
	}
	out := ev1.CatalogRecord{Source: "docker", Name: s.Name, Version: strings.TrimPrefix(image.selector, "sha256:"),
		Image: ref, Provenance: source, LaunchArgs: slices.Clone(s.Command)}
	out.Repository = catalogRepository(knownDockerSource(entry))
	for _, tool := range s.Tools {
		out.Tools = append(out.Tools, tool.Name)
	}
	return out, nil
}

func (s dockerCatalogServer) unsupportedLaunchFields() []string {
	counted := []struct {
		name  string
		count int
	}{
		{"volumes", len(s.Volumes)}, {"oauth", len(s.OAuth)},
		{"user", len(s.User)}, {"remote", len(s.Remote.URL)},
	}
	out := make([]string, 0, len(counted)+1)
	for _, field := range counted {
		if field.count != 0 {
			out = append(out, field.name)
		}
	}
	if s.LongLived {
		out = append(out, "longLived")
	}
	return out
}

type dockerConfigSchema struct {
	Name       string
	Properties map[string]struct {
		Type, Format, Description string
		Default                   *string
		Enum                      []string
	}
	Required []string
}

func (s dockerCatalogServer) applyConfiguration(record *ev1.CatalogRecord) error {
	inputs, err := dockerConfigInputs(s.Config)
	if err != nil {
		return err
	}
	secret := make(map[string]bool, len(s.Secrets))
	for _, field := range s.Secrets {
		secret[field.Env] = true
		in := catalogInput{Name: field.Env, Description: field.Description, IsSecret: true, IsRequired: true}
		if err := appendDockerFact(record, in, "secrets"); err != nil {
			return err
		}
	}
	for _, raw := range s.Env {
		var in catalogInput
		if err := json.Unmarshal(raw, &in); err != nil {
			return connectorNeedsReview("env")
		}
		if secret[in.Name] {
			continue
		}
		if err := appendDockerFact(record, dockerEnv(in, inputs), "env"); err != nil {
			return err
		}
	}
	record.Hosts, err = dockerCatalogHosts(s.AllowHosts)
	return err
}

func dockerEnv(in catalogInput, config map[string]catalogInput) catalogInput {
	if in.Value == nil {
		return in
	}
	value := *in.Value
	key := strings.TrimSuffix(strings.TrimPrefix(value, "{{"), "}}")
	if option, ok := config[key]; ok && key != value {
		option.Name = in.Name
		return option
	}
	if strings.ContainsAny(value, "{}") || secretscan.Contains(value) {
		in.Value, in.IsRequired = nil, true
	}
	return in
}

func dockerConfigInputs(raw []json.RawMessage) (map[string]catalogInput, error) {
	out := make(map[string]catalogInput)
	for _, item := range raw {
		var schema dockerConfigSchema
		if err := json.Unmarshal(item, &schema); err != nil || schema.Name == "" {
			return nil, connectorNeedsReview("config")
		}
		for name, property := range schema.Properties {
			key := schema.Name + "." + name
			if _, exists := out[key]; exists {
				return nil, connectorNeedsReview("config")
			}
			out[key] = catalogInput{Description: property.Description, Default: property.Default,
				Format: cmp.Or(property.Format, property.Type), Choices: property.Enum, IsRequired: slices.Contains(schema.Required, name)}
		}
	}
	return out, nil
}

func appendDockerFact(record *ev1.CatalogRecord, in catalogInput, property string) error {
	duplicate := slices.ContainsFunc(record.Configuration, func(f ev1.CatalogFact) bool { return f.Name == in.Name })
	if duplicate || !wv1.ValidMCPEnvironment([]string{in.Name}, "") || checkCatalogInput(in, record.Configuration, property) {
		return connectorNeedsReview(property)
	}
	record.Configuration = append(record.Configuration, in.fact(record.Provenance, property))
	return nil
}

func dockerCatalogHosts(raw []string) ([]string, error) {
	if len(raw) > 16 {
		return nil, connectorNeedsReview("allowHosts")
	}
	var hosts []string
	for _, authority := range raw {
		host, port := authority, "443"
		if strings.Contains(authority, ":") {
			var err error
			host, port, err = net.SplitHostPort(authority)
			if err != nil {
				return nil, connectorNeedsReview("allowHosts")
			}
		}
		number, err := strconv.Atoi(port)
		if len(host) > 253 || !outboundHost.MatchString(host) || err != nil || number < 1 || number > 65535 {
			return nil, connectorNeedsReview("allowHosts")
		}
		hosts = append(hosts, net.JoinHostPort(host, strconv.Itoa(number)))
	}
	return hosts, nil
}

func missingDockerFields(fields []string) error {
	return connectorNeedsReview(strings.Join(fields[:min(8, len(fields))], ", "))
}
