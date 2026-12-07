package svc

import (
	"net/http"
	"testing"
)

func TestConnectorReadRefusesCredentialRedirect(t *testing.T) {
	t.Parallel()
	calls := 0
	client := &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "api.example.com" || r.Header.Get("X-API-Key") != "fixture-token" {
			t.Fatal("credential was attached to an unreviewed request")
		}
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{
			"Location": {"https://other.example.com/resource"},
		}, Body: http.NoBody}, nil
	})}
	result, err := readConnectorPeer(t.Context(), client, connectorRead{origin: "https://api.example.com", route: "/resource",
		headers: http.Header{"X-Api-Key": {"fixture-token"}}}, []string{"fixture-token"})
	if err != nil || result.Status != http.StatusFound || calls != 1 {
		t.Fatalf("redirect was followed or lost: %d, %d requests, %v", result.Status, calls, err)
	}
}
