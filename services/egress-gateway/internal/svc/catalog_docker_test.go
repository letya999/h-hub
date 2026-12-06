package svc

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestDockerOverviewIdentifiesOnlyTheLinkedProject(t *testing.T) {
	t.Parallel()
	const unrelated = `<a href="https://github.com/example/docs">some docs</a>`
	const project = `<a data-slot="external-link" href="https://github.com/example/project"><svg data-testid="GithubIcon"></svg></a>`
	if repo := parseDockerOverviewRepository([]byte(unrelated + project)); repo == nil || repo.URL != "https://github.com/example/project" {
		t.Fatalf("unexpected overview source: %+v", repo)
	}
	if repo := parseDockerOverviewRepository([]byte(project + strings.Replace(project, "example/project", "example/other", 1))); repo != nil {
		t.Fatalf("ambiguous overview source: %+v", repo)
	}
}

func TestDockerCatalogDoesNotApplyHostVolumes(t *testing.T) {
	t.Parallel()
	pin := "mcp/sample@sha256:" + strings.Repeat("a", 64)
	entry := dockerCatalogEntry{Type: "image", Image: pin}
	entry.Snapshot.Server = dockerCatalogServer{Name: "sample", Type: "server", Image: pin, Volumes: []string{"workspace:/data"}}
	raw, err := json.Marshal(struct{ Servers []dockerCatalogEntry }{[]dockerCatalogEntry{entry}})
	if err != nil {
		t.Fatal(err)
	}
	record, err := parseDockerCatalog(dockerCatalogRoot+"sample/overview", raw, "")
	if herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("a catalog volume escaped the worker's launch contract: %+v, %v", record, err)
	}
}

func TestDockerCatalogAcceptsTheHubImageLink(t *testing.T) {
	t.Parallel()
	want := dockerCatalogRoot + "notion/overview"
	for _, path := range []string{"/mcp/server/notion/overview", "/mcp/server/notion", "/r/mcp/notion", "/r/mcp/notion/"} {
		got, err := dockerCatalogLink(path)
		if err != nil || got != want {
			t.Fatalf("%s did not resolve to one catalog entry: %q, %v", path, got, err)
		}
	}
	for _, path := range []string{"/r/mcp/notion/extra", "/r/other/notion", "/r/mcp/", "/r/mcp/Notion"} {
		if _, err := dockerCatalogLink(path); err == nil {
			t.Fatalf("%s was accepted as a catalog entry", path)
		}
	}
}

func TestDockerCatalogFactsRetainPublicConfigurationAndSecretNames(t *testing.T) {
	t.Parallel()
	pin := "mcp/sample@sha256:" + strings.Repeat("a", 64)
	source := dockerCatalogRoot + "sample/overview"
	raw := []byte(`{"servers":[{"type":"image","image":"` + pin + `","source":"https://github.com/example/storage","snapshot":{"server":{"type":"server",
		"name":"sample","image":"` + pin + `","allowHosts":["api.example.com"],
		"secrets":[{"env":"API_TOKEN"}],"env":[{"name":"FORMAT","value":"{{sample.format}}"},{"name":"OUTPUT","value":"stdio"}],
		"config":[{"name":"sample","required":["format"],"properties":{"format":{"type":"string",
			"default":"text","enum":["text","json"]}}}]}}}]}`)
	record, err := parseDockerCatalog(source, raw, "")
	if err != nil || len(record.Configuration) != 3 || !reflect.DeepEqual(record.Hosts, []string{"api.example.com:443"}) {
		t.Fatalf("Docker configuration: %+v, %v", record, err)
	}
	secret, config, constant := record.Configuration[0], record.Configuration[1], record.Configuration[2]
	if roles := [...]string{secret.Role, config.Role, constant.Role}; roles != [...]string{"secret", "config", "constant"} ||
		config.Source != source || !config.Required {
		t.Fatalf("unexpected roles or source: %+v", record.Configuration)
	}
	if config.Default == nil || *config.Default != "text" || len(config.Choices) != 2 {
		t.Fatalf("schema constraints were lost: %+v", config)
	}
	if record.Repository == nil || record.Repository.URL != "https://github.com/example/storage" {
		t.Fatalf("Docker catalog source was lost: %+v", record.Repository)
	}
}

func TestDockerCatalogNamesTheConfigurationItCannotLaunch(t *testing.T) {
	t.Parallel()
	server := dockerCatalogServer{Volumes: []string{"workspace:/data"}, User: "root", LongLived: true}
	err := missingDockerFields(server.unsupportedLaunchFields())
	var refusal *herrors.Error
	if !errors.As(err, &refusal) || refusal.Key != "err.connector-needs-review" {
		t.Fatalf("the refusal did not carry the launch reason: %v", err)
	}
	if got := refusal.Args["part"]; got != "volumes, user, longLived" {
		t.Fatalf("the refusal did not name the missing launch parts: %v", got)
	}
}

func TestDockerCatalogChecksRemoteAgainstTheSnapshot(t *testing.T) {
	t.Parallel()
	const endpoint = "https://fixture.example/mcp"
	entry := dockerCatalogEntry{Type: "remote", Endpoint: endpoint}
	entry.Snapshot.Server.Name = "sample"
	entry.Snapshot.Server.Type = "remote"
	entry.Snapshot.Server.Remote.URL = endpoint
	entry.Snapshot.Server.Remote.Transport = "streamable-http"
	source := dockerCatalogRoot + "sample/overview"
	record, err := dockerRemoteRecord(source, "", entry)
	want := ev1.CatalogRecord{Source: "docker", Name: "sample", Version: "1", RemoteURL: endpoint, Provenance: source}
	if err != nil || !reflect.DeepEqual(record, want) {
		t.Fatalf("ordinary remote was not resolved: %+v, %v", record, err)
	}
	entry.Endpoint = "https://other.example/mcp"
	if _, err := dockerRemoteRecord(source, "", entry); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("remote endpoint differed from the published snapshot: %v", err)
	}
}
