package v1

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/idna"
)

// ParseFormOrigin permits plain HTTP only for a browser on the Docker host.
func ParseFormOrigin(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || FormHostname(u) == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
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

// FormHostname normalizes equivalent host spellings for origin policies.
func FormHostname(u *url.URL) string {
	host := strings.TrimSuffix(u.Hostname(), ".")
	if address, err := netip.ParseAddr(host); err == nil {
		return address.Unmap().String()
	}
	ascii, err := idna.Lookup.ToASCII(host)
	if err != nil {
		return ""
	}
	return strings.ToLower(ascii)
}

// RecipientAuthority renders the same canonical host for approval and intake.
func RecipientAuthority(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" || !slices.Contains([]string{"http", "https"}, u.Scheme) {
		return ""
	}
	host := FormHostname(u)
	if host == "" {
		return ""
	}
	if port := u.Port(); port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return u.Scheme + "://" + host
}
