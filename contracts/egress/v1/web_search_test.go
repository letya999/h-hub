package v1

import (
	"strings"
	"testing"
)

func TestWebSearchProjectsOnlyBoundedPublicResultFields(t *testing.T) {
	t.Parallel()
	const hit = `{"url":"https://example.com","title":"fixture","content":"description","credentials":"discard"}`
	raw := []byte(`{"results":[{"url":"https://user:password@example.com","title":"private"},` +
		strings.Repeat(hit+",", 9) + hit + `]}`)
	got, err := ProjectWebSearch(raw, "synthetic-credential")
	if err != nil || len(got.Results) != 8 || got.Results[0].URL != "https://example.com" || got.Results[0].Title != "fixture" {
		t.Fatalf("unexpected search projection: %v", err)
	}
	escaped := []byte(`{"results":[{"url":"https://example.com","title":"fixture","content":"synthetic-\u0063redential"}]}`)
	if got, err := ProjectWebSearch(escaped, "synthetic-credential"); err == nil || len(got.Results) != 0 {
		t.Fatal("provider reflected a credential in the result")
	}
}
