package svc

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestBasicCredentialsStayAtTheReviewedPeer(t *testing.T) {
	t.Parallel()
	const user, password = "fixture-identity", "fixture:password"
	access := ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationHTTPRead, Origin: "https://analytics.example", Paths: []string{"/sources"}},
		ConnectorApplication: ev1.ConnectorApplication{Basic: &ev1.ConnectorBasic{Username: "login", Password: "password"}}}
	binding := cv1.ConnectorBinding{Request: "req-basic-fixture", Owner: "alice", Space: "fixture", Recipe: "remote:analytics@1",
		Scope: access.Scope(), Fields: "login,password"}
	if !access.Binds(binding) {
		t.Fatal("Basic credentials did not bind to the declared endpoint")
	}
	conflict := access
	conflict.Headers = map[string]string{"Authorization": "token"}
	if conflict.Valid() {
		t.Fatal("Basic could overwrite a declared Authorization header")
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(user + ":" + password))
	client := &http.Client{Transport: fixtureTransport(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "Basic "+encoded || req.URL.String() != "https://analytics.example/sources" {
			t.Error("Basic credentials did not reach the exact reviewed peer")
		}
		body := fmt.Sprintf(`{"echo":%q,"source":"fixture-data"}`, user+" "+password+" "+encoded)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	result, err := readReviewedAccess(t.Context(), client, access, connectorRead{route: "/sources"}, map[string]string{"login": user, "password": password})
	if err != nil || string(result.Body) != `{"echo":"[redacted] [redacted] [redacted]","source":"fixture-data"}` {
		t.Fatalf("Basic credential reflection was not removed: %v", err)
	}
	if _, _, err := connectorCredentialHeaders(access, map[string]string{"login": "left:right", "password": password}); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatal("a username containing the HTTP Basic delimiter was accepted")
	}
}
