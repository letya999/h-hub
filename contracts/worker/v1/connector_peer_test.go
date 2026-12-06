package v1

import "testing"

func TestValidCredentialEnvironment(t *testing.T) {
	t.Parallel()
	for _, binding := range []string{"", "ACCESS_KEY", "ACCESS_KEY,APP_KEY"} {
		if !ValidCredentialEnvironment(binding) {
			t.Errorf("refused supported peer binding %+v", binding)
		}
	}
	for _, binding := range []string{"APP_KEY,ACCESS_KEY", "ACCESS_KEY,ACCESS_KEY",
		"ACCESS_KEY,", "A,B,C,D,E,F,G,H,I", "access_key"} {
		if ValidCredentialEnvironment(binding) {
			t.Errorf("accepted invalid peer binding %+v", binding)
		}
	}
}
