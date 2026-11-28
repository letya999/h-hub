// Package endpoints parses the deployment's service endpoint table.
package endpoints

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Table maps a service name to its internal base URL.
type Table map[string]string

// Parse reads the compact deployment form: space-separated name=url entries.
func Parse(raw string) (Table, error) {
	out := Table{}
	for _, field := range strings.Fields(raw) {
		name, value, ok := strings.Cut(field, "=")
		if !ok || name == "" || value == "" {
			return nil, fmt.Errorf("endpoint entry %q must be name=url", field)
		}
		if out[name] != "" {
			return nil, fmt.Errorf("duplicate endpoint for %s", name)
		}
		if err := Validate(value); err != nil {
			return nil, fmt.Errorf("endpoint %s: %w", name, err)
		}
		out[name] = value
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("endpoint table is empty")
	}
	return out, nil
}

// Validate accepts only a direct internal HTTP base URL.
func Validate(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("must be an http://host[:port] base URL")
	}
	if !validShape(u) {
		return fmt.Errorf("must be an http://host[:port] base URL")
	}
	return validHostPort(u)
}

func validShape(u *url.URL) bool {
	return u.Scheme == "http" && u.Host != "" && u.Path == "" &&
		u.RawQuery == "" && u.Fragment == "" && u.User == nil
}

func validHostPort(u *url.URL) error {
	if !hostRe.MatchString(u.Hostname()) {
		return fmt.Errorf("host must be a DNS name")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("port out of range")
		}
	}
	return nil
}

var hostRe = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)

// Required parses raw and requires each named service exactly once.
func Required(raw string, names ...string) (Table, error) {
	t, err := Parse(raw)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if t[name] == "" {
			return nil, fmt.Errorf("missing endpoint for %s", name)
		}
	}
	return t, nil
}

// String renders the table deterministically in Parse's input form.
func (t Table) String() string {
	names := make([]string, 0, len(t))
	for name := range t {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, name+"="+t[name])
	}
	return strings.Join(parts, " ")
}
