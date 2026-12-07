package svc

import (
	"fmt"
	"testing"

	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestSmitheryEntryResolvesToPublishedDirectMCP(t *testing.T) {
	t.Parallel()
	const page = smitheryCatalog + "vercel/grep"
	source, endpoint, err := catalogEntry("https://smithery.ai/server/vercel/grep?capability=tools")
	if err != nil || [2]string{source, endpoint} != [2]string{"smithery", page} {
		t.Fatalf("entry was not normalized to the public catalog: %v", err)
	}
	const unrelated = `<article><code>https://description.example/mcp</code></article>`
	record, err := parseCatalog(source, endpoint, []byte(unrelated+connectCard("https://mcp.grep.app/")), "")
	if err != nil || [2]string{record.RemoteURL, record.Provenance} != [2]string{"https://mcp.grep.app/", page} || record.Access != nil {
		t.Fatalf("direct MCP endpoint was not retrieved from the Connect card: %v", err)
	}
}

func TestSmitheryRejectsUnpublishedAndProxiedAddresses(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`<article><code>https://example.com/mcp</code></article>`,
		connectCard("https://test.run.tools/mcp"), connectCard("https://server.smithery.ai/linear"),
		connectCard("https://grafana.mcp.hhub.invalid/mcp"), connectCard("https://example.com/mcp?token=stale"),
		connectCard("https://first.example/mcp") + connectCard("https://second.example/mcp"),
	} {
		if _, err := parseSmitheryCatalog(smitheryCatalog+"vercel/grep", []byte(raw)); herrors.CodeOf(err) != herrors.CodeInvalid {
			t.Fatalf("expected a refusal for a missing or ambiguous public endpoint: %v", err)
		}
	}
}

func connectCard(endpoint string) string {
	return fmt.Sprintf(`<div data-slot="card-header"><div data-slot="card-title">Connect</div></div>
	<div data-slot="card-content" class="content"><div><code>%s</code><button aria-label="Copy to clipboard"></button></div></div>`, endpoint)
}
