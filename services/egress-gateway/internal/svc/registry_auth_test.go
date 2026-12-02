package svc

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/letya999/h-hub/shared/testkit"
)

const pullChallenge = `Bearer realm="https://auth.docker.io/scoped/pull",service="registry.docker.io",scope="repository:example/test:pull"`

func TestRegistryFollowsReviewedPullChallenge(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.catalog-sources-as-data.pull-scope")
	reg := openRegistry(t.Context(), registryImage{host: "docker.io", name: "example/test"})
	var calls int
	reg.client.Transport = fixtureTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		switch calls {
		case 1:
			assertRegistryRequest(t, req, "registry-1.docker.io", "", "")
			resp := registryResponse(http.StatusUnauthorized, "")
			resp.Header.Set("WWW-Authenticate", pullChallenge)
			return resp, nil
		case 2:
			assertRegistryRequest(t, req, "auth.docker.io", "", "/scoped/pull")
			query := req.URL.Query()
			if query.Get("service") != "registry.docker.io" || query.Get("scope") != "repository:example/test:pull" {
				t.Fatalf("unexpected token request parameters: %v", query)
			}
			return registryResponse(http.StatusOK, `{"access_token":"fixture-pull-token"}`), nil
		default:
			assertRegistryRequest(t, req, "registry-1.docker.io", "Bearer fixture-pull-token", "")
			return registryResponse(http.StatusOK, `{"schemaVersion":2}`), nil
		}
	})
	if _, _, err := reg.manifest("fixture"); err != nil || calls != 3 {
		t.Fatalf("registry did not complete one challenge and retry: %v (%d requests)", err, calls)
	}
}

func TestRegistryRefusesACrossScopeChallenge(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.catalog-sources-as-data.pull-scope")
	for _, tc := range []struct{ changed, with string }{
		{"auth.docker.io", "example.org"},
		{"example/test:pull", "example/other:pull"},
		{"example/test:pull", "example/test:pull,push"},
		{"service=\"registry.docker.io\"", "service=\"other.docker.io\""},
	} {
		reg := openRegistry(t.Context(), registryImage{host: "docker.io", name: "example/test"})
		var calls int
		reg.client.Transport = fixtureTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			assertRegistryRequest(t, req, "registry-1.docker.io", "", "")
			resp := registryResponse(http.StatusUnauthorized, "")
			resp.Header.Set("WWW-Authenticate", strings.Replace(pullChallenge, tc.changed, tc.with, 1))
			return resp, nil
		})
		_, _, err := reg.manifest("fixture")
		testkit.Deny(t, "adr.catalog-sources-as-data.pull-scope", err != nil && calls == 1)
	}
}

func assertRegistryRequest(t *testing.T, req *http.Request, host, authorization, path string) {
	t.Helper()
	if req.URL.Host != host || req.Header.Get("Authorization") != authorization || path != "" && req.URL.Path != path {
		t.Fatalf("unexpected %s request to %s%s", req.Method, req.URL.Host, req.URL.Path)
	}
}

func registryResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}
