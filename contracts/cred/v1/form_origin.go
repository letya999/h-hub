package v1

import (
	"fmt"
	"net/url"
	"slices"
)

// ParseFormOrigin permits plain HTTP only for a browser on the Docker host.
func ParseFormOrigin(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return nil, fmt.Errorf("invalid credential form origin")
	}
	if u.Path != "" && u.Path != "/" {
		return nil, fmt.Errorf("credential form origin contains a path")
	}
	if u.Scheme == "https" || u.Scheme == "http" && slices.Contains([]string{"127.0.0.1", "localhost", "::1"}, u.Hostname()) {
		return u, nil
	}
	return nil, fmt.Errorf("credential form origin requires HTTPS or loopback")
}
