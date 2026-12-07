package svc

import (
	"context"
	"fmt"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestCatalogSelectsAnOfflineOCIWithoutLocalRegistration(t *testing.T) {
	t.Parallel()
	const toolhiveURL = toolhiveRaw + "live-clock/server.json"
	const registryURL = "https://registry.modelcontextprotocol.io/v0.1/servers/io.example%2Flive-clock/versions/1"
	const image = "ghcr.io/example/live-clock:1"
	const server = `{"name":"io.example/live-clock","version":"1","packages":[{"registryType":"oci","identifier":"` + image + `","transport":{"type":"stdio"}}]}`
	for _, tc := range []struct{ url, source, body string }{
		{toolhiveURL, "toolhive", server},
		{registryURL, "mcp", fmt.Sprintf(`{"server":%s,"_meta":{"io.modelcontextprotocol.registry/official":{"status":"active"}}}`, server)},
	} {
		t.Run(tc.source, func(t *testing.T) {
			t.Parallel()
			src, endpoint, err := catalogEntry(tc.url)
			if err != nil || [2]string{src, endpoint} != [2]string{tc.source, tc.url} {
				t.Fatalf("unexpected catalog route %q %q: %v", src, endpoint, err)
			}
			record, err := parseCatalog(src, endpoint, []byte(tc.body), "")
			if err != nil || [3]string{record.Name, record.Version, record.Image} != [3]string{"io.example/live-clock", "1", image} {
				t.Fatalf("unexpected OCI candidate %+v: %v", record, err)
			}
		})
	}
}

func TestCatalogChecksCredentialsBeforeNormalizingQuery(t *testing.T) {
	t.Parallel()
	req := ev1.CatalogReq{Query: fmt.Sprintf("AKIA%016d", 1), Source: "mcp"}
	if _, err := (CatalogRecipes{}).searchCatalog(t.Context(), req); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("search accepted credential-like input: %v", err)
	}
}

func TestCatalogRemovesSecretValuesAndReportsTheRemoval(t *testing.T) {
	t.Parallel()
	const row = `{"name":"io.example/fixture","version":"1","remotes":[{"type":"streamable-http","url":"https://example.org/mcp",
		"headers":[{"name":"Authorization","isSecret":true,"isRequired":true,"default":"fixture-secret","value":"fixture-secret"}]}]}`
	record, err := parseCatalog("toolhive", toolhiveRaw+"fixture/server.json", []byte(row), "")
	if err != nil || !record.SecretRemoved || record.Access == nil || record.Access.Application.Headers["Authorization"] != "api_key" {
		t.Fatalf("expected the credential field without its stored value: %v", err)
	}
}

func TestToolhiveOutboundBecomesLaunchHosts(t *testing.T) {
	t.Parallel()
	const image = "ghcr.io/example/live-clock:1"
	meta := `"_meta":{"io.modelcontextprotocol.registry/publisher-provided":{"io.github.stacklok":{"` + image + `":{"status":"Active","permissions":{"network":{"outbound":%s}}}}}}`
	server := `{"name":"io.example/live-clock","version":"1","packages":[{"registryType":"oci","identifier":"` + image + `","transport":{"type":"stdio"}}],` + meta + `}`
	record, err := parseCatalog("toolhive", toolhiveRaw+"live-clock/server.json",
		[]byte(fmt.Sprintf(server, `{"allow_host":[".example.com","api.other.io"],"allow_port":[443,8443]}`)), "")
	if err != nil {
		t.Fatalf("declared outbound refused: %v", err)
	}
	want := []string{".example.com:443", ".example.com:8443", "api.other.io:443", "api.other.io:8443"}
	if fmt.Sprint(record.Hosts) != fmt.Sprint(want) {
		t.Fatalf("outbound did not fold into launch hosts: %v", record.Hosts)
	}
	for _, outbound := range []string{
		`{"insecure_allow_all":true,"allow_host":[".example.com"]}`,
		`{"allow_host":["*.example.com"]}`,
		`{"allow_host":["https://example.com"]}`,
		`{"allow_host":[".example.com"],"allow_port":[0]}`,
	} {
		if _, err := parseCatalog("toolhive", toolhiveRaw+"live-clock/server.json", []byte(fmt.Sprintf(server, outbound)), ""); err == nil {
			t.Fatalf("outbound %s accepted without review", outbound)
		}
	}
}

func TestOfficialRegistryBrowserLinkPinsPublishedVersion(t *testing.T) {
	t.Parallel()
	const host = "https://registry.modelcontextprotocol.io"
	const name = "io.example/clock"
	const api = host + "/v0.1/servers/io.example%2Fclock/versions/"
	source, endpoint, err := catalogEntry(host + "/?q=io.example%2Fclock")
	if err != nil || [2]string{source, endpoint} != [2]string{"mcp", api + "latest"} {
		t.Fatalf("browser link did not select the exact server: %v", err)
	}
	body := `{"server":{"name":"` + name + `","version":"1.2","remotes":[{"type":"streamable-http","url":"https://clock.example/mcp"}]},
		"_meta":{"io.modelcontextprotocol.registry/official":{"status":"active"}}}`
	record, err := parseCatalog(source, endpoint, []byte(body), "")
	if err != nil || [2]string{record.Provenance, record.Version} != [2]string{api + "1.2", "1.2"} {
		t.Fatalf("mutable catalog link did not retain the exact published version: %v", err)
	}
}

func TestOfficialRegistryRejectsAmbiguousBrowserSearch(t *testing.T) {
	t.Parallel()
	const host = "https://registry.modelcontextprotocol.io"
	for _, query := range []string{"?q=clock", "?q=io.example%2Fa&q=io.example%2Fb", "?q=io.example%2Fclock&limit=100"} {
		if _, _, err := catalogEntry(host + "/" + query); err == nil {
			t.Fatalf("ambiguous browser search was accepted: %s", query)
		}
	}
}

func TestToolHiveCatalogLinksResolveOnlyPublishedEntries(t *testing.T) {
	t.Parallel()
	const official = toolhiveRawRoot + "official/servers/some-tool/server.json"
	const webOfficial = toolhiveWeb + "blob/main/registries/official/servers/some-tool/server.json"
	const webDirectory = toolhiveWeb + "tree/main/registries/official/servers/some-tool"
	for _, input := range []string{official, webOfficial, webDirectory, webDirectory + "/"} {
		source, endpoint, err := catalogEntry(input)
		if err != nil || [2]string{source, endpoint} != [2]string{"toolhive", official} {
			t.Fatalf("catalog link %q resolved to %q %q: %v", input, source, endpoint, err)
		}
	}
	for _, input := range []string{webDirectory + "/nested", webDirectory + "/../other", webOfficial + "?raw=1",
		toolhiveWeb + "tree/fork/registries/official/servers/some-tool", toolhiveRawRoot + "other/servers/some-tool/server.json"} {
		if _, _, err := catalogEntry(input); err == nil {
			t.Fatalf("unexpected catalog link accepted: %q", input)
		}
	}
}

func TestCatalogOCIRequiresThePublishedDigest(t *testing.T) {
	t.Parallel()
	const image = "ghcr.io/example/live-clock"
	record := ev1.CatalogRecord{Image: image + ":published", Source: "mcp", Name: "io.example/clock", Version: "1"}
	resolve := func(_ context.Context, r ev1.ImageReq) (ev1.Image, error) {
		pin := image + "@sha256:published"
		if r.Reference == image+":different" {
			pin = image + "@sha256:different"
		}
		return ev1.Image{Reference: pin}, nil
	}
	draft, err := matchCatalogImage(t.Context(), record, image+":alias", resolve)
	if err != nil || [2]string{draft.Image, draft.Name} != [2]string{image + "@sha256:published", record.Name} {
		t.Fatalf("matching image did not inherit its published entry: %v", err)
	}
	if _, err := matchCatalogImage(t.Context(), record, image+":different", resolve); herrors.CodeOf(err) != herrors.CodeConflict {
		t.Fatalf("mismatched image pin accepted: %v", err)
	}
}

func TestImageEntrypointUsesOnlyTheReviewedSearchPath(t *testing.T) {
	t.Parallel()
	argv, err := withImagePath([]string{"/usr/bin/env", "sh", "-c", "exec time-server"},
		[]string{"PATH=/opt/uv-tools/bin:/usr/bin", "UNRELATED=discard"})
	want := "[/usr/bin/env PATH=/opt/uv-tools/bin:/usr/bin sh -c exec time-server]"
	if got := fmt.Sprint(argv); err != nil || got != want {
		t.Fatalf("launch %q, want %q: %v", got, want, err)
	}
	if _, err := withImagePath([]string{"sh"}, []string{"PATH=.:/bin"}); err == nil {
		t.Fatal("unreviewable relative executable path accepted")
	}
}
