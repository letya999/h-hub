package secretscan

import (
	"strings"
	"testing"
)

func TestContainsCredentialShapes(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"gh" + "p_" + strings.Repeat("sample", 5),
		"github_pat_" + strings.Repeat("sample", 5),
		"glpat-" + strings.Repeat("sample", 5),
		"sk-" + "ant-" + strings.Repeat("sample", 5),
		"eyJ" + "fixture.verified.signed",
		"-----BEGIN PRIVATE " + "KEY-----\nfixture\n-----END PRIVATE KEY-----",
		"uZaL9mGpW1d0_QT8kNcvfD3hR2AgXy6B",
		"API_KEY=fixture-value",
		"export EXAMPLE_TOKEN=fixture-value",
		"password: fixture-value",
		"пароль=fixture-value",
		"https://user:fixture-value@example.invalid/path",
		"cred://account/example",
		"123456789:" + strings.Repeat("abc", 10),
	} {
		if !Contains(text) {
			t.Fatalf("credential shape missed: %q", text)
		}
	}
}

func TestContainsRefusesOrdinaryText(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"Review commit 61e60db9c75c578b98a527fd4f02f10b4b919fc0",
		"TOKEN is missing; paste it into the approved form",
		"HOME=/tmp",
		"note=value",
	} {
		if Contains(text) {
			t.Fatalf("ordinary text mistaken for a credential: %q", text)
		}
	}
}
