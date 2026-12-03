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
		{`{"groups":[["password","username"]]}`, true},
		{`{"groups":[["username","injected"]]}`, false},
		{`{"groups":[["username","username"]]}`, false},
		{`{"groups":[["username","password"]],"Required":false}`, false},
		{`not JSON`, false},
	} {
		wire := fmt.Appendf(nil, `{"choices":[{"message":{"content":%q}}]}`, tc.content)
		if groups := validateFormGroups(f, wire); (groups != nil) != tc.valid {
			t.Errorf("unexpected layout validation for %q", tc.content)
		}
	}
}
