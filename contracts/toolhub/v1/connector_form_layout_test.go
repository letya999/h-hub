package v1

import (
	"fmt"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
)

func TestCredentialLayoutMayOnlyGroupApprovedFields(t *testing.T) {
	t.Parallel()
	f := cv1.FormDefinition{Fields: []cv1.FormField{{ID: "username"}, {ID: "password"}}}
	for _, tc := range []struct {
		content string
		valid   bool
	}{
		{`{"screens":[{"step":"input","template":"fields","groups":[["password","username"]]},{"step":"check","template":"progress"}]}`, true},
		{`{"screens":[{"step":"input","template":"fields","groups":[["username","injected"]]},{"step":"check","template":"progress"}]}`, false},
		{`{"screens":[{"step":"input","template":"fields","groups":[["username","username"]]},{"step":"check","template":"progress"}]}`, false},
		{`{"screens":[{"step":"input","template":"fields","groups":[["username","password"]],"Required":false}]}`, false},
		{`{"screens":[{"step":"input","template":"file","groups":[["username","password"]]},{"step":"check","template":"progress"}]}`, false},
		{`not JSON`, false},
	} {
		wire := fmt.Appendf(nil, `{"choices":[{"message":{"content":%q}}]}`, tc.content)
		if screens := validateFormScreens(f, wire); (screens != nil) != tc.valid {
			t.Errorf("unexpected layout validation for %q", tc.content)
		}
	}
}
