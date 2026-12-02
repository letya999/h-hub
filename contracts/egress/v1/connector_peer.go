package v1

import (
	"net/url"
	"path"
	"strings"
)

// ConnectorRoute accepts paths for a reviewed read surface. Only canonical
// paths are accepted, so proxy and upstream cannot disagree on the route.
func ConnectorRoute(route string) bool {
	return strings.HasPrefix(route, "/") && route == path.Clean(route) &&
		!strings.ContainsAny(route, "%?#\\\x00\r\n")
}

// ConnectorOrigin is the exact HTTPS origin that may receive a credential.
func ConnectorOrigin(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 1024 || u.Hostname() == "" || u.Port() != "" || strings.HasSuffix(u.Host, ":") {
		return false
	}
	origin := "https://" + u.Host
	return raw == origin || raw == origin+"/"
}
