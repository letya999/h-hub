package svc

import (
	"io"
	"net/http"
	"strings"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestConnectorEgressRefusesItsOwnFormHost(t *testing.T) {
	t.Parallel()
	c := Credentials{FormHost: "forms.example"}
	for _, target := range []string{"https://forms.example", "https://FORMS.example./connector-form", "https://forms.example:8443/mcp"} {
		if _, err := c.remoteMCP(t.Context(), ev1.RemoteReq{URL: target}); herrors.CodeOf(err) != herrors.CodeForbidden {
			t.Fatalf("remote peer accepted the form host: %v", err)
		}
		if client := c.connectorReadClient(target); client != nil {
			t.Fatal("credentialed read accepted the form host")
		}
	}
	if c.connectorReadClient("https://forms.example.other.test") == nil {
		t.Fatal("unrelated host was blocked")
	}
	c.FormHost = "xn--bcher-kva.example"
	if !c.ownFormHost("https://Bücher.example./connector-form") {
		t.Fatal("the equivalent internationalized form host was not blocked")
	}
}

func TestConnectorReadDoesNotFollowRedirectToForm(t *testing.T) {
	t.Parallel()
	client := &http.Client{Transport: fixtureTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "peer.example" || req.Header.Get("Authorization") != "Bearer synthetic" {
			t.Fatal("credential reached an unapproved host")
		}
		return &http.Response{StatusCode: http.StatusTemporaryRedirect,
			Header: http.Header{"Location": {"https://forms.example/connector-form"}},
			Body:   io.NopCloser(strings.NewReader("")), Request: req}, nil
	})}
	call := connectorRead{origin: "https://peer.example", route: "/check",
		headers: http.Header{"Authorization": {"Bearer synthetic"}}}
	result, err := readConnectorPeer(t.Context(), client, call, []string{"synthetic"})
	if err != nil || result.Status != http.StatusTemporaryRedirect {
		t.Fatalf("credentialed read did not stop at the redirect: %d %v", result.Status, err)
	}
}
