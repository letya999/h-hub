package svc

import (
	"errors"
	"testing"

	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestCompileExecutorDomain(t *testing.T) {
	t.Parallel()
	base, err := layerDocs("platform/layer")
	if err != nil {
		t.Fatal(err)
	}
	setLeaf(base, "tools.core", []string{"probe"})
	for _, tc := range []struct {
		name   string
		choice map[string]any
		key    string
	}{
		{"toolhub", map[string]any{"executor": "toolhub"}, ""},
		{"harness", map[string]any{"executor": "harness"}, ""},
		{"harness with owner acceptance", map[string]any{"executor": "harness", "accept_native_limits": true}, ""},
		{"toolhub cannot accept native limits", map[string]any{"executor": "toolhub", "accept_native_limits": true}, "err.invalid-arg"},
		{"unknown executor", map[string]any{"executor": "other"}, "err.invalid-arg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			docs, err := layerDocs("platform/layer")
			if err != nil {
				t.Fatal(err)
			}
			setLeaf(docs, "tools.core", []string{"probe"})
			setLeaf(docs, "tools.executors", map[string]any{"probe": tc.choice})
			_, err = compileSet(layerSet{{role: "platform", docs: docs}})
			checkExecutorCompile(t, err, tc.key)
		})
	}
}

func checkExecutorCompile(t *testing.T, err error, key string) {
	t.Helper()
	if key == "" {
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	var rejected *herrors.Error
	if !errors.As(err, &rejected) || rejected.Key != key {
		t.Fatalf("expected %s, got %v", key, err)
	}
}
