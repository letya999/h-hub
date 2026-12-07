package svc

import (
	"strings"
	"testing"

	"github.com/letya999/h-hub/shared/locale"
)

func TestConnectorWritePromptEscapesBidi(t *testing.T) {
	t.Parallel()
	args := "{\"note\":\"left\u202eright\u2028line\U000e0001end\"}"
	prompt, err := connectorWritePrompt(connectorWrite{Actual: "store_note", Args: args}, locale.EN)
	want := "Run store_note once?\nArguments: " + `{"note":"left\u202eright\u2028line\U000e0001end"}`
	if err != nil || prompt != want {
		t.Fatalf("prompt = %q, %v", prompt, err)
	}
	for _, rejected := range []string{`[{"note":"batch"}]`, `{"note":"` + strings.Repeat("x", connectorWritePromptBytes) + `"}`} {
		if _, err := connectorWritePrompt(connectorWrite{Actual: "store_note", Args: rejected}, locale.EN); err == nil {
			t.Errorf("accepted invalid approval arguments of length %d", len(rejected))
		}
	}
}
