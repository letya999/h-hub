package svc

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const dockerCatalogRoot = "https://hub.docker.com/mcp/server/"
const dockerCatalogLimit = 8 << 20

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
	return c.parseDockerCatalog(ctx, source, raw, choice)
}

func (c CatalogRecipes) discoverDockerOCI(ctx context.Context, image inspectedImage) (ev1.CatalogRecord, error) {
	var out ev1.CatalogRecord
	name, ok := strings.CutPrefix(image.requested.host+"/"+image.requested.name, "docker.io/mcp/")
	if !ok || !toolhiveEntry.MatchString(name) {
		return out, herrors.New(herrors.CodeNotFound, "err.connector-source")
	}
	record, err := c.readDockerCatalog(ctx, dockerCatalogRoot+name+"/overview", "")
	if err != nil {
		return out, err
	}
	if record.Image == "" {
		return out, herrors.New(herrors.CodeNotFound, "err.connector-source")
	}
	published, err := resolveImage(ctx, ev1.ImageReq{Reference: record.Image})
	if err != nil {
		return out, err
	}
	if published.Reference != image.Reference {
		return out, herrors.New(herrors.CodeNotFound, "err.connector-source")
	}
	record.Image = image.Reference
	return record, nil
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
	if layer.MediaType != "application/json" || layer.Size <= 0 || layer.Size > dockerCatalogLimit {
		return nil, fmt.Errorf("invalid Docker catalog layer")
	}
	return registry.blob(layer.Digest, layer.Size)
}

type dockerCatalogEntry struct {
	Type, Image, Endpoint string
	Snapshot              struct{ Server dockerCatalogServer }
}

type dockerCatalogServer struct {
	Name, Type, Image, User      string
	LongLived                    bool
	Command, AllowHosts, Volumes []string
	Env, Config                  []json.RawMessage
	OAuth                        json.RawMessage
	Secrets                      []struct{ Env string }
	Tools                        []struct{ Name string }
	Remote                       struct {
		URL       string
		Transport string `json:"transport_type"`
		Headers   map[string]string
	}
}

func (c CatalogRecipes) parseDockerCatalog(ctx context.Context, source string, raw []byte, choice string) (ev1.CatalogRecord, error) {
	var index struct{ Servers []dockerCatalogEntry }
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
	if missing := server.missingLaunchFields(); len(missing) != 0 {
		return ev1.CatalogRecord{}, missingDockerFields(missing)
	}
	return record, nil
}

func dockerRemoteRecord(source, choice string, entry dockerCatalogEntry) (ev1.CatalogRecord, error) {
	s := entry.Snapshot.Server
	if s.Type != "remote" || entry.Endpoint != s.Remote.URL {
		return ev1.CatalogRecord{}, connectorNeedsReview("remote endpoint")
	}
	if len(s.Remote.Headers)+len(s.Secrets) > 0 {
		return ev1.CatalogRecord{}, connectorMissingConfig("remote.headers, secrets")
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
	for _, tool := range s.Tools {
		out.Tools = append(out.Tools, tool.Name)
	}
	return out, nil
}

// missingLaunchFields names the launch or access facts this installation
// cannot yet derive from the Docker catalog entry itself, in stable order.
func (s dockerCatalogServer) missingLaunchFields() []string {
	counted := []struct {
		name  string
		count int
	}{
		{"allowHosts", len(s.AllowHosts)}, {"volumes", len(s.Volumes)}, {"env", len(s.Env)},
		{"config", len(s.Config)}, {"oauth", len(s.OAuth)}, {"secrets", len(s.Secrets)},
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

func missingDockerFields(fields []string) error {
	return connectorMissingConfig(strings.Join(fields[:min(8, len(fields))], ", "))
}
