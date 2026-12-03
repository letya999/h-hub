package v1

import (
	"net/url"
	"path"
	"regexp"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
)

// SSEMessages pins the POST path and the name of its optional session identifier.
type SSEMessages struct {
	Path  string `json:"path"`
	Query string `json:"query,omitempty"`
}

var ssePath = regexp.MustCompile(`^/[a-zA-Z0-9_./~-]{0,511}$`)
var sseQuery = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,63}$`)
var sseSession = regexp.MustCompile(`^[a-zA-Z0-9_.~-]{1,256}$`)

func (p SSEMessages) Valid(endpoint string) bool {
	u, err := url.Parse(endpoint)
	return err == nil && validSSEEndpoint(u) &&
		validSSEPath(p.Path) && (p.Query == "" || sseQuery.MatchString(p.Query))
}

func validSSEEndpoint(u *url.URL) bool {
	return u.Hostname() != "" && (u.Scheme == "https" || cv1.LocalOAuthOrigin(u)) &&
		u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && u.RawPath == "" && validSSEPath(u.Path)
}

func validSSEPath(value string) bool {
	return ssePath.MatchString(value) && path.Clean(value) == value && !strings.Contains(value, "//")
}

func (p SSEMessages) AllowsPost(stream, target *url.URL) bool {
	if !sameSSEOrigin(stream, target) || target.Path != p.Path || target.RawPath != "" || target.ForceQuery {
		return false
	}
	return p.validSession(target.RawQuery)
}

func sameSSEOrigin(stream, target *url.URL) bool {
	return target.Scheme == stream.Scheme && target.Host == stream.Host && target.User == nil && target.Fragment == ""
}

func (p SSEMessages) validSession(raw string) bool {
	if p.Query == "" {
		return raw == ""
	}
	query, err := url.ParseQuery(raw)
	values := query[p.Query]
	return err == nil && len(query) == 1 && len(values) == 1 && sseSession.MatchString(values[0])
}
