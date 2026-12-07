package svc

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const smitheryCatalog = "https://www.smithery.ai/servers/"

var smitheryEntry = regexp.MustCompile(`^/servers?/([a-zA-Z0-9][a-zA-Z0-9._-]{0,79}/[a-zA-Z0-9][a-zA-Z0-9._-]{0,79})/?$`)

// shortcut: consume the public Connect card while Smithery has no current registry API; reject markup changes.
var smitheryConnect = regexp.MustCompile(`(?is)data-slot="card-title"\s*>\s*Connect\s*</div>\s*</div>\s*<div\b[^>]*data-slot="card-content"[^>]*>\s*<div\b[^>]*>\s*<code\b[^>]*>\s*(https://[^\s<>]+)\s*</code>\s*<button\b[^>]*aria-label="Copy to clipboard"[^>]*>`)

func smitheryHost(host string) bool {
	host = strings.ToLower(host)
	return slices.Contains([]string{"smithery.ai", "www.smithery.ai"}, host)
}

func smitheryLink(u *url.URL) (string, error) {
	match := smitheryEntry.FindStringSubmatch(u.EscapedPath())
	if match == nil || u.ForceQuery || !slices.Contains([]string{"", "capability=tools"}, u.RawQuery) {
		return "", fmt.Errorf("an exact Smithery server entry is required")
	}
	return smitheryCatalog + match[1], nil
}

func parseSmitheryCatalog(source string, raw []byte) (ev1.CatalogRecord, error) {
	match := smitheryConnect.FindAllSubmatch(raw, 2)
	if len(match) != 1 {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.smithery-endpoint")
	}
	endpoint, err := remoteURL(html.UnescapeString(string(match[0][1])))
	if err != nil || retiredSmitheryProxy(endpoint) || localMCPAddress(endpoint) {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.smithery-endpoint")
	}
	out := remoteCatalogRecord(endpoint)
	out.Provenance = source
	out.Publisher, _, _ = strings.Cut(strings.TrimPrefix(source, smitheryCatalog), "/")
	return out, nil
}

func retiredSmitheryProxy(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil {
		return true
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	return slices.ContainsFunc([]string{"smithery.ai", "run.tools"}, func(domain string) bool {
		return host == domain || strings.HasSuffix(host, "."+domain)
	})
}
