package v1

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"github.com/letya999/h-hub/shared/testkit"
)

func TestCommandTemplateEncodingIgnoresSchemaObjectOrder(t *testing.T) {
	t.Parallel()
	first := CommandTemplate{Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"label":{"type":"string","maxLength":80}}}`)}
	second := CommandTemplate{Parameters: json.RawMessage(`{"properties":{"label":{"maxLength":80,"type":"string"}},"additionalProperties":false,"type":"object"}`)}
	one, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	two, err := json.Marshal(second)
	if err != nil || !bytes.Equal(one, two) {
		t.Fatalf("schema changed after reordering an object: %v", err)
	}
}

func TestReviewedCommandBindsOnlyDeclaredArguments(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.command-recipes.bounded-call")
	plan := CommandTemplate{Argv: []string{"/bin/echo", "{label}"}, TimeoutMillis: 1000, OutputBytes: 256,
		Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["label"],"properties":{"label":{"type":"string","pattern":"^[a-z ]+$"}}}`)}
	if err := plan.Validate(); err != nil {
		t.Fatal(err)
	}
	argv, err := plan.Bind(json.RawMessage(`{"label":"two words"}`))
	if err != nil || !slices.Equal(argv, []string{"/bin/echo", "two words"}) {
		t.Fatalf("a parameter did not stay in one argument: %v, %v", argv, err)
	}
	for _, invalid := range []string{`{}`, `{"label":null}`, `{"label":"outside;schema"}`, `{"label":"allowed","extra":"unexpected"}`} {
		_, err := plan.Bind(json.RawMessage(invalid))
		testkit.Deny(t, "adr.command-recipes.bounded-call", err != nil)
	}
}
