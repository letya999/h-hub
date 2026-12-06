package svc

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

var (
	imageName         = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*(/[a-z0-9]+([._-][a-z0-9]+)*)+$`)
	imageTag          = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)
	imageDigest       = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	githubPackagePath = regexp.MustCompile(`^/([A-Za-z0-9][A-Za-z0-9_-]{0,99})/[A-Za-z0-9][A-Za-z0-9_.-]{0,99}/pkgs/container/(.{1,300}?)/?$`)
)

func githubPackageOCI(raw string) string {
	u, err := publicURL(raw)
	if err != nil || u.Host != "github.com" {
		return ""
	}
	parts := githubPackagePath.FindStringSubmatch(u.Path)
	if parts == nil || strings.ContainsAny(parts[2], ":@") {
		return ""
	}
	image := "ghcr.io/" + strings.ToLower(parts[1]+"/"+parts[2])
	if u.RawQuery != "" || u.ForceQuery {
		query, err := url.ParseQuery(u.RawQuery)
		tags := query["tag"]
		if err != nil || len(query) != 1 || len(tags) != 1 {
			return ""
		}
		image += ":" + tags[0]
	}
	if _, err := imageReference(image); err != nil {
		return ""
	}
	return image
}

func dockerHubImage(raw string) string {
	u, err := publicURL(raw)
	if err != nil || u.Host != "hub.docker.com" || u.RawQuery != "" || u.ForceQuery {
		return ""
	}
	image, ok := strings.CutPrefix(strings.TrimSuffix(u.Path, "/"), "/r/")
	if !ok || strings.Count(image, "/") != 1 || strings.HasPrefix(image, "mcp/") || !imageName.MatchString(image) {
		return ""
	}
	return "docker.io/" + image
}

type registryImage struct {
	host, name, selector string
}

func (i registryImage) sameRepository(other registryImage) bool {
	return i.host == other.host && i.name == other.name
}

func imageReference(ref string) (registryImage, error) {
	var out registryImage
	host, rest, _ := strings.Cut(ref, "/")
	if !ev1.CatalogOCIAddress(ref) || len(ref) > 400 || strings.HasPrefix(rest, "hhub-packages/") {
		return out, fmt.Errorf("unsupported OCI registry")
	}
	name, selector, pin := strings.Cut(rest, "@")
	if !pin {
		var tagged bool
		name, selector, tagged = strings.Cut(rest, ":")
		if !tagged {
			selector = "latest"
		}
	}
	if !imageName.MatchString(name) || pin && !imageDigest.MatchString(selector) || !pin && !imageTag.MatchString(selector) {
		return out, fmt.Errorf("OCI reference needs an explicit tag or digest")
	}
	return registryImage{host, name, selector}, nil
}

type imageRegistry struct {
	ctx    context.Context
	client *http.Client
	base   string
	header http.Header
	auth   registryAuth
}

func openRegistry(ctx context.Context, in registryImage) imageRegistry {
	host, authHost, service := in.host, in.host, in.host
	if host == "docker.io" {
		host, authHost, service = "registry-1.docker.io", "auth.docker.io", "registry.docker.io"
	}
	return imageRegistry{
		ctx: ctx, client: publicClient(), base: "https://" + host + "/v2/" + in.name,
		auth: registryAuth{host: authHost, service: service, scope: "repository:" + in.name + ":pull"},
		header: http.Header{"Accept": {"application/vnd.oci.image.index.v1+json", "application/vnd.oci.image.manifest.v1+json",
			"application/vnd.docker.distribution.manifest.list.v2+json", "application/vnd.docker.distribution.manifest.v2+json"}},
	}
}

type descriptor struct {
	Digest, MediaType string
	Size              int64
	Platform          struct{ OS, Architecture string }
}

type imageManifest struct {
	SchemaVersion int
	ArtifactType  string
	Config        descriptor
	Layers        []descriptor
	Manifests     []descriptor
}

func digestOf(body []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(body)) }

func (r *imageRegistry) manifest(ref string) (imageManifest, string, error) {
	var out imageManifest
	raw, err := r.manifestPayload(ref)
	if err != nil {
		return out, "", err
	}
	digest := digestOf(raw)
	if err := json.Unmarshal(raw, &out); err != nil || out.SchemaVersion != 2 || imageDigest.MatchString(ref) && ref != digest {
		return out, "", fmt.Errorf("invalid OCI manifest or digest")
	}
	return out, digest, nil
}

func (r *imageRegistry) platformManifest(ref string) (imageManifest, string, error) {
	m, pin, err := r.manifest(ref)
	if err != nil || len(m.Manifests) == 0 {
		return m, pin, err
	}
	selected := ""
	for _, entry := range m.Manifests {
		if entry.Platform.OS == "linux" && entry.Platform.Architecture == "amd64" {
			if selected != "" || !imageDigest.MatchString(entry.Digest) {
				return m, "", fmt.Errorf("ambiguous platform manifest")
			}
			selected = entry.Digest
		}
	}
	if selected == "" {
		return m, "", fmt.Errorf("no matching Linux image")
	}
	return r.manifest(selected)
}

type imageCommand struct {
	argv             []string
	env              []string
	catalog, workDir string
	source, revision string
}

func (r imageRegistry) blob(pin string, limit int64) ([]byte, error) {
	if !imageDigest.MatchString(pin) {
		return nil, fmt.Errorf("OCI blob digest required")
	}
	client := publicClient("pkg-containers.githubusercontent.com", "production.cloudflare.docker.com", "production.cloudfront.docker.com")
	raw, err := downloadLimit(r.ctx, client, r.base+"/blobs/"+pin, r.header.Clone(), limit)
	if err != nil {
		return nil, err
	}
	if digestOf(raw) != pin {
		return nil, fmt.Errorf("OCI blob digest mismatch")
	}
	return raw, nil
}

func (r imageRegistry) command(pin string) (imageCommand, error) {
	var out imageCommand
	raw, err := r.blob(pin, maxResponse)
	if err != nil {
		return out, err
	}
	var config struct {
		OS, Architecture string
		Config           struct {
			Entrypoint, Cmd []string
			WorkingDir      string
			Env             []string
			Labels          map[string]string
			Volumes         map[string]json.RawMessage
		}
	}
	if err := json.Unmarshal(raw, &config); err != nil || config.OS != "linux" ||
		config.Architecture != "amd64" || len(config.Config.Volumes) != 0 || !wv1.ValidOCIWorkDir(config.Config.WorkingDir) {
		return out, fmt.Errorf("invalid OCI configuration or declared volume")
	}
	argv := append(slices.Clone(config.Config.Entrypoint), config.Config.Cmd...)
	if len(argv) == 0 || len(argv) > 32 {
		return out, fmt.Errorf("missing or oversized OCI command")
	}
	if !path.IsAbs(argv[0]) {
		if !imageTag.MatchString(argv[0]) {
			return out, fmt.Errorf("unsupported OCI entrypoint")
		}
		argv = append([]string{"/usr/bin/env"}, argv...)
	}
	out.catalog = config.Config.Labels["io.modelcontextprotocol.server.name"]
	out.source = config.Config.Labels["org.opencontainers.image.source"]
	out.revision = config.Config.Labels["org.opencontainers.image.revision"]
	out.workDir = config.Config.WorkingDir
	out.env = config.Config.Env
	out.argv, err = withImagePath(argv, config.Config.Env)
	return out, err
}

func withImagePath(argv, imageEnv []string) ([]string, error) {
	idx := slices.IndexFunc(imageEnv, func(env string) bool { return strings.HasPrefix(env, "PATH=") })
	if idx < 0 {
		return argv, nil
	}
	value := strings.TrimPrefix(imageEnv[idx], "PATH=")
	for _, entry := range strings.Split(value, ":") {
		if !path.IsAbs(entry) || path.Clean(entry) != entry || strings.ContainsAny(entry, " \t\r\n=") {
			return nil, fmt.Errorf("non-canonical image PATH")
		}
	}
	if argv[0] == "/usr/bin/env" {
		argv = argv[1:]
	}
	return append([]string{"/usr/bin/env", imageEnv[idx]}, argv...), nil
}

func resolveImage(ctx context.Context, r ev1.ImageReq) (ev1.Image, error) {
	out, err := resolvePublicImage(ctx, r.Reference)
	if err != nil {
		return out.Image, imageResolutionError(err)
	}
	return out.Image, nil
}

func imageResolutionError(err error) error {
	var status upstreamStatus
	if errors.As(err, &status) {
		refusal := herrors.Wrap(herrors.CodeUnavailable, "err.catalog-upstream-http", err)
		refusal.Args = map[string]any{"provider": "OCI", "status": int(status)}
		return refusal
	}
	return connectorNeedsReview("Linux amd64 OCI image")
}

type inspectedImage struct {
	ev1.Image
	requested        registryImage
	catalog          string
	source, revision string
	env              []string
}

func resolvePublicImage(ctx context.Context, ref string) (inspectedImage, error) {
	var out inspectedImage
	in, err := imageReference(ref)
	if err != nil {
		return out, err
	}
	reg := openRegistry(ctx, in)
	manifest, pin, err := reg.platformManifest(in.selector)
	if err != nil {
		return out, err
	}
	command, err := reg.command(manifest.Config.Digest)
	if err != nil {
		return out, err
	}
	out.Image = ev1.Image{Reference: in.host + "/" + in.name + "@" + pin, Argv: command.argv, WorkDir: command.workDir}
	out.requested, out.catalog = in, command.catalog
	out.source, out.revision = command.source, command.revision
	out.env = command.env
	return out, nil
}
