package v1

import (
	"net/url"
	"regexp"
	"strings"
)

var githubSourcePath = regexp.MustCompile(`^/([A-Za-z0-9][A-Za-z0-9_-]{0,99}/[A-Za-z0-9][A-Za-z0-9_.-]{0,99})(?:/tree/([^/]+))?/?$`)

// GitSourceLink recognizes public repository addresses and explicit revisions.
func GitSourceLink(raw string) (repository, revision string) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil ||
		u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
		return "", ""
	}
	parts := githubSourcePath.FindStringSubmatch(u.Path)
	if parts == nil {
		return "", ""
	}
	return strings.ToLower(strings.TrimSuffix(parts[1], ".git")), parts[2]
}
