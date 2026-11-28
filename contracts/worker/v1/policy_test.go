package v1

import (
	"strings"
	"testing"
)

func TestParsePolicyAcceptsExplicitJSON(t *testing.T) {
	t.Parallel()
	p, err := ParsePolicy([]byte(`{"max_per_user":2,"max_total":8,"profiles":{"terminal":{"image":"hhub-terminal-worker:local","entrypoint":"/cellinit","memory_bytes":1073741824,"nano_cpus":1000000000,"pids":64}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if p.MaxPerUser != 2 || p.MaxTotal != 8 || p.Profiles["terminal"].Entrypoint != "/cellinit" {
		t.Fatalf("parsed policy: %+v", p)
	}
}

func TestParsePolicyRefusesCorruptInput(t *testing.T) {
	t.Parallel()
	for name, raw := range map[string]string{
		"malformed JSON":           `{`,
		"missing limits":           `{"profiles":{"terminal":{"image":"hhub-terminal-worker:local","entrypoint":"/cellinit","memory_bytes":1,"nano_cpus":1,"pids":1}}}`,
		"missing terminal profile": `{"max_per_user":1,"max_total":1,"profiles":{}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := ParsePolicy([]byte(raw))
			if err == nil || !strings.Contains(err.Error(), "worker policy") {
				t.Fatalf("ParsePolicy error = %v", err)
			}
		})
	}
}
