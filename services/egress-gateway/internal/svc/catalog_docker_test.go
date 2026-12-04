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

func TestDockerCatalogDoesNotApplyHostVolumes(t *testing.T) {
	t.Parallel()
	pin := "mcp/sample@sha256:" + strings.Repeat("a", 64)
	entry := dockerCatalogEntry{Type: "image", Image: pin}
	entry.Snapshot.Server = dockerCatalogServer{Name: "sample", Type: "server", Image: pin, Volumes: []string{"workspace:/data"}}
	raw, err := json.Marshal(struct{ Servers []dockerCatalogEntry }{[]dockerCatalogEntry{entry}})
	if err != nil {
		t.Fatal(err)
	}
	record, err := (CatalogRecipes{}).parseDockerCatalog(t.Context(), dockerCatalogRoot+"sample/overview", raw, "")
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

func TestDockerCatalogNamesTheDeclarationsItCannotLaunch(t *testing.T) {
	t.Parallel()
	server := dockerCatalogServer{Volumes: []string{"workspace:/data"}, User: "root", LongLived: true}
	_, err := dockerBridgeRecord(ev1.CatalogRecord{}, server)
	var refusal *herrors.Error
	if !errors.As(err, &refusal) || refusal.Key != "err.connector-launch-fields" {
		t.Fatalf("the refusal did not carry the launch reason: %v", err)
	}
	if got := refusal.Args["fields"]; got != "volumes, user, longLived" {
		t.Fatalf("the refusal did not name the blocking declarations: %v", got)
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

func TestDockerCatalogMatchesAllDeclaredCredentialEnv(t *testing.T) {
	t.Parallel()
	server := dockerCatalogServer{Secrets: []struct{ Env string }{{"FIXTURE_TOKEN"}, {"FIXTURE_BASE"}, {"FIXTURE_KEY"}}}
	profile := catalogAccess{PeerEnv: "FIXTURE_KEY,FIXTURE_TOKEN", Access: ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{PeerURLEnv: "FIXTURE_BASE"}}}
	if !server.matchesPeerEnv(profile) {
		t.Fatal("refused two credentials and the reviewed local base URL")
	}
	profile.PeerEnv = "FIXTURE_TOKEN"
	if server.matchesPeerEnv(profile) {
		t.Fatal("approved a catalog entry with a missing credential")
	}
}
