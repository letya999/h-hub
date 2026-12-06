package svc

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/egress-gateway/internal/gitsource"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func matchCatalogImage(ctx context.Context, record ev1.CatalogRecord, requested string,
	resolve func(context.Context, ev1.ImageReq) (ev1.Image, error)) (ev1.CatalogRecord, error) {
	if record.Image == "" {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.connector-source")
	}
	pin, err := resolve(ctx, ev1.ImageReq{Reference: requested})
	if err != nil {
		return ev1.CatalogRecord{}, err
	}
	return matchCatalogPin(ctx, record, pin.Reference, resolve)
}

func (c CatalogRecipes) verifiedImageSource(ctx context.Context, image inspectedImage,
	fetch func(context.Context, string) ([]byte, error)) (ev1.CatalogRecord, error) {
	repo, branch := ev1.GitSourceLink(image.source)
	if repo == "" || branch != "" || !wv1.ValidGitCommit(image.revision) {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeNotFound, "err.connector-source")
	}
	canonical, commit, err := gitsource.ResolveCommit(ctx, repo, image.revision, fetch)
	if err != nil {
		return ev1.CatalogRecord{}, err //nolint:wrapcheck // preserve GitHub's refusal
	}
	if canonical != repo || commit != image.revision {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeConflict, "err.connector-pin-mismatch")
	}
	base := "https://raw.githubusercontent.com/" + repo + "/" + commit + "/"
	record, err := c.readImageDeclarations(ctx, base, image, fetch)
	if err != nil {
		return ev1.CatalogRecord{}, err
	}
	publisher, _, _ := strings.Cut(repo, "/")
	record.Source, record.Name, record.Version, record.Publisher = "github", repo, commit, publisher
	record.Image = image.Reference
	record.Repository = &ev1.CatalogRevision{URL: "https://github.com/" + repo, Commit: commit}
	return record, nil
}

func (c CatalogRecipes) readImageDeclarations(ctx context.Context, base string, image inspectedImage,
	fetch func(context.Context, string) ([]byte, error)) (ev1.CatalogRecord, error) {
	server, err := readOptionalDeclaration(ctx, base+"server.json", fetch)
	if err != nil {
		return ev1.CatalogRecord{}, err
	}
	if len(server) != 0 {
		doc, err := decodeCatalog("toolhive", base+"server.json", server)
		if err != nil {
			return ev1.CatalogRecord{}, connectorNeedsReview("server.json")
		}
		record, err := catalogRecord("toolhive", base+"server.json", doc, "")
		if err != nil {
			return record, err
		}
		declared, err := imageReference(record.Image)
		if err != nil || !declared.sameRepository(image.requested) {
			return ev1.CatalogRecord{}, herrors.New(herrors.CodeConflict, "err.connector-pin-mismatch")
		}
		return record, nil
	}
	if docker, err := c.dockerSourceRecord(ctx, image.source); err == nil || herrors.CodeOf(err) == herrors.CodeConflict {
		return docker, err
	}
	return pinnedConfiguration(ctx, base, image, fetch)
}

func readOptionalDeclaration(ctx context.Context, address string,
	fetch func(context.Context, string) ([]byte, error)) ([]byte, error) {
	raw, err := fetch(ctx, address)
	if herrors.CodeOf(err) == herrors.CodeNotFound {
		return nil, nil
	}
	if len(raw) > 128<<10 {
		return nil, connectorNeedsReview("source declaration size")
	}
	return raw, err
}

func (c CatalogRecipes) dockerSourceRecord(ctx context.Context, source string) (ev1.CatalogRecord, error) {
	if c.Sources.DockerArtifact == "" {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeNotFound, "err.connector-source")
	}
	raw, err := loadDockerCatalog(ctx, c.Sources.DockerArtifact)
	if err != nil {
		return ev1.CatalogRecord{}, herrors.Wrap(herrors.CodeUnavailable, "err.unavailable", err)
	}
	var index dockerCatalogIndex
	if json.Unmarshal(raw, &index) != nil {
		return ev1.CatalogRecord{}, connectorNeedsReview("Docker catalog")
	}
	repository, _ := ev1.GitSourceLink(source)
	var candidates []dockerCatalogEntry
	for _, entry := range index.Servers {
		if entry.Type == "image" && dockerSourceRepository(entry) == repository {
			candidates = append(candidates, entry)
		}
	}
	if len(candidates) > 1 {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeConflict, "err.connector-image-ambiguous")
	}
	if len(candidates) == 0 {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeNotFound, "err.connector-source")
	}
	entry := candidates[0]
	return parseDockerCatalog(dockerCatalogRoot+entry.Snapshot.Server.Name+"/overview", raw, "")
}

func dockerSourceRepository(entry dockerCatalogEntry) string {
	repo, _ := ev1.GitSourceLink(knownDockerSource(entry))
	return repo
}

func knownDockerSource(entry dockerCatalogEntry) string {
	for _, raw := range []json.RawMessage{entry.Source, entry.Snapshot.Source, entry.Snapshot.Server.Source} {
		var link string
		if len(raw) == 0 {
			continue
		}
		if json.Unmarshal(raw, &link) != nil {
			var source struct{ URL string }
			if json.Unmarshal(raw, &source) == nil {
				link = source.URL
			}
		}
		if ref := catalogRepository(link); ref != nil {
			return ref.URL
		}
	}
	return ""
}

func catalogRepository(raw string) *ev1.CatalogRevision {
	repo, revision := ev1.GitSourceLink(raw)
	if repo == "" {
		return nil
	}
	return &ev1.CatalogRevision{URL: "https://github.com/" + repo, Commit: revision}
}

func pinnedConfiguration(ctx context.Context, base string, img inspectedImage,
	fetch func(context.Context, string) ([]byte, error)) (ev1.CatalogRecord, error) {
	out := ev1.CatalogRecord{Provenance: base}
	smithery, err := readOptionalDeclaration(ctx, base+"smithery.yaml", fetch)
	if err != nil {
		return out, err
	}
	config, err := decodeSmitheryInputs(smithery)
	if err != nil {
		return out, err
	}
	for _, name := range []string{".env.example", "Dockerfile"} {
		raw, err := readOptionalDeclaration(ctx, base+name, fetch)
		if err != nil {
			return out, err
		}
		appendDeclarationEnvironment(&out, strings.Split(string(raw), "\n"), base+name, config)
	}
	if len(out.Configuration) == 0 && len(config) == 0 {
		return out, connectorNeedsReview("server.json, smithery.yaml or .env.example")
	}
	appendDeclarationEnvironment(&out, img.env, img.Reference, config)
	if len(out.Configuration) == 0 {
		return out, connectorNeedsReview("server.json, smithery.yaml or .env.example")
	}
	return out, nil
}

func decodeSmitheryInputs(raw []byte) (map[string]catalogInput, error) {
	var smithery struct {
		Start struct {
			Config dockerConfigSchema `yaml:"configSchema"`
		} `yaml:"startCommand"`
	}
	if len(raw) != 0 && yaml.Unmarshal(raw, &smithery) != nil {
		return nil, connectorNeedsReview("smithery.yaml")
	}
	out := make(map[string]catalogInput)
	for field, value := range smithery.Start.Config.Properties {
		out[compactConfigName(field)] = catalogInput{Description: value.Description, Format: value.Format,
			IsSecret: value.Format == "password", IsRequired: slices.Contains(smithery.Start.Config.Required, field)}
	}
	return out, nil
}

func appendDeclarationEnvironment(out *ev1.CatalogRecord, lines []string, source string, config map[string]catalogInput) {
	for _, line := range lines {
		field, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "ENV "), "=")
		field = strings.TrimSpace(field)
		if len(out.Configuration) >= 24 || !wv1.ValidMCPEnvironment([]string{field}, "") ||
			slices.ContainsFunc(out.Configuration, func(f ev1.CatalogFact) bool { return f.Name == field }) {
			continue
		}
		in := config[compactConfigName(field)]
		in.Name = field
		fact := in.fact(source, "environmentVariables")
		fact.Required, fact.Proposed = false, true
		out.Configuration = append(out.Configuration, fact)
	}
}

func compactConfigName(s string) string {
	return strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(s))
}

func matchCatalogPin(ctx context.Context, record ev1.CatalogRecord, pin string,
	resolve func(context.Context, ev1.ImageReq) (ev1.Image, error)) (ev1.CatalogRecord, error) {
	published, err := resolve(ctx, ev1.ImageReq{Reference: record.Image})
	if err != nil {
		return ev1.CatalogRecord{}, err
	}
	if pin != published.Reference {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeConflict, "err.stale")
	}
	record.Image = pin
	return record, nil
}
