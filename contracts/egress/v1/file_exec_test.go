package v1

import (
	"encoding/json"
	"strings"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

func TestFileDeliveryRejectsUnboundRoutesAndInvalidPaths(t *testing.T) {
	t.Parallel()
	command := FileCommand{Executor: "fixture-reader", Digest: "sha256:" + strings.Repeat("a", 64), Tool: "read_file",
		Path: "profiles/key", Format: "bytes", Fields: "key", FileFlag: "--config", Probe: json.RawMessage(`{"item":"health"}`),
		Launch: wv1.CommandTemplate{Argv: []string{TrustedExecutorDir + "/fixture-reader", "{item}"}, TimeoutMillis: 500, OutputBytes: 1024,
			Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["item"],"properties":{"item":{"type":"string"}}}`)}}
	binding := cv1.ConnectorBinding{Request: "req-file-scope", Owner: "fixture", Space: "space", Recipe: "command:fixture@1",
		Scope: command.Scope(), Fields: "key"}
	request := FileExecReq{Command: command, Binding: binding, Arguments: json.RawMessage(`{"item":"allowed"}`)}
	if _, err := request.ReviewedArgv(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../key", "/absolute/key", "profiles/../key", "profiles/other"} {
		request.Command.Path = path
		if _, err := request.ReviewedArgv(); err == nil {
			t.Errorf("accepted changed file destination %q", path)
		}
	}
	request.Command = command
	request.Arguments = json.RawMessage(`{"item":"--unapproved"}`)
	if _, err := request.ReviewedArgv(); err == nil {
		t.Fatal("an argument substituted a reviewed CLI flag")
	}
}
