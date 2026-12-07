package secretscan

import (
	"strings"
	"testing"
)

func TestContains(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		"gh" + "p_" + strings.Repeat("sample", 5):                              true,
		"sk-" + "ant-" + strings.Repeat("sample", 5):                           true,
		"eyJ" + "fixture.verified.signed":                                      true,
		"-----BEGIN PRIVATE " + "KEY-----\nfixture\n-----END PRIVATE KEY-----": true,
		"uZaL9mGpW1d0_QT8kNcvfD3hR2AgXy6B":                                     true,
		"API_KEY=fixture-value":                                                true,
		"STRIPE_KEY=fixture-value":                                             true,
		"export EXAMPLE_TOKEN=fixture-value":                                   true,
		"password: kX9v2mQ7pLzR4w":                                             true,
		"пароль=jq7Xk2M9zP":                                                    true,
		"Bearer abcdef1234567890":                                              true,
		"https://user:fixture-value@example.invalid/path":                      true,
		"cred://account/example":                                               true,
		"123456789:" + strings.Repeat("abc", 10):                               true,
		"Review commit 61e60db9c75c578b98a527fd4f02f10b4b919fc0":               false,
		"TOKEN is missing; paste it into the approved form":                    false,
		"HOME=/tmp":            false,
		"note=value":           false,
		"max_tokens=4096":      false,
		"tokenizer=gpt2-bpe":   false,
		"token: expired":       false,
		"Пароль: потом пришлю": false,
		"2026-12-05T17:49:04Z ingest sha=61e60db9c75c578b98a527fd4f02f10b4b919fc0 done": false,
		"apiKey := cfg.APIKey":    false,
		"password: fixture-value": false,
	}
	for text, want := range cases {
		if got := Contains(text); got != want {
			t.Errorf("%q: got %v, want %v", text, got, want)
		}
	}
}
