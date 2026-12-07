package v1

import (
	"net/url"
	"strconv"
	"strings"
)

// LocalOAuthOrigin is the exact browser origin eligible for an installed socket.
func LocalOAuthOrigin(u *url.URL) bool {
	if u == nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil || u.Fragment != "" {
		return false
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	return err == nil && port != 0 && u.Host == "127.0.0.1:"+strconv.FormatUint(port, 10)
}

func ParseLoopbackOAuthEndpoint(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || !LocalOAuthOrigin(u) || len(raw) > 1024 || u.RawQuery != "" || u.ForceQuery ||
		u.RawPath != "" || strings.ContainsAny(raw, "#{}") {
		return nil
	}
	return u
}
