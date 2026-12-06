package svc

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
)

func TestReviewedVerificationRejectsAnonymousAndInsufficientRights(t *testing.T) {
	t.Parallel()
	access := ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationHTTPRead, Origin: "https://fixture.example"},
		ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "token", "X-Workspace": "workspace"}},
		Verification: &ev1.ConnectorVerification{Path: "/permission",
			AccountKey: "account", PermissionKey: "permission", Permission: "read",
			Skippable: []string{"workspace"}, MissingFieldHeader: "X-Required-Field",
		}}
	for _, tc := range []struct {
		name, body        string
		want              cv1.ConnectorOutcome
		challenge, status int
	}{
		{"confirmed", `{"account":"fixture","permission":"read"}`, "confirmed", 401, 200},
		{"active-account", `{"account":"fixture","permission":true}`, "confirmed", 401, 200},
		{"inactive-account", `{"account":"fixture","permission":false}`, "insufficient-rights", 401, 200},
		{"scope", `{"account":"fixture","permission":"login"}`, "insufficient-rights", 401, 200},
		{"missing-account", `{"permission":"read"}`, "insufficient-rights", 401, 200},
		{"anonymous", `{"account":"anonymous","permission":"read"}`, "review-required", 200, 200},
		{"needs-known-field", "", "needs-field", 401, 422},
		{"needs-originally-optional-field", "", "needs-field", 401, 422},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := &http.Client{Transport: verificationTransport(func(r *http.Request) *http.Response {
				status := tc.status
				if r.Header.Get("Authorization") == "" {
					status = tc.challenge
				}
				h := http.Header{"X-Required-Field": {"workspace"}}
				return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(tc.body))}
			})}
			out, err := verifyReviewedAccess(t.Context(), client, verificationTestAccess(access, tc.name), map[string]string{"token": "fixture-canary"})
			if err != nil || out.Verification != tc.want || len(out.Body) != 0 {
				t.Fatalf("verified %q, want %q: %v", out.Verification, tc.want, err)
			}
			assertVerificationAudit(t, out, tc.want)
			if tc.want == "needs-field" && out.NeededField != "workspace" {
				t.Error("the result did not identify the reviewed optional field")
			}
		})
	}
}

func assertVerificationAudit(t *testing.T, out ev1.ConnectorReadResp, want cv1.ConnectorOutcome) {
	t.Helper()
	if got := connectorUseResult(out, nil, true); got != want {
		t.Errorf("verification audit recorded %q, want %q", got, want)
	}
}

func verificationTestAccess(access ev1.ConnectorAccess, scenario string) ev1.ConnectorAccess {
	if scenario == "active-account" || scenario == "inactive-account" {
		policy := *access.Verification
		policy.Permission = "true"
		access.Verification = &policy
	}
	if scenario == "needs-originally-optional-field" {
		policy := *access.Verification
		policy.Optional, policy.Skippable = policy.Skippable, nil
		access.Verification = &policy
	}
	return access
}

type verificationTransport func(*http.Request) *http.Response

func (f verificationTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodGet || r.URL.String() != "https://fixture.example/permission" {
		return nil, fmt.Errorf("verification reached a different method or recipient")
	}
	return f(r), nil
}
