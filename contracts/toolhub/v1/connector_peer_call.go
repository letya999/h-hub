package v1

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TrustedFileRecipe(name, version string, command ev1.FileCommand) (Recipe, error) {
	if !command.Valid() || !ValidToolName(command.Tool) {
		return Recipe{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return Recipe{Registry: "command", Name: name, Version: version,
		Source: RecipeSource{Kind: "package", Lock: command.Digest}, Launch: RecipeLaunch{Transport: "adapter:trusted-cli", File: &command},
		Inventory: RecipeInventory{Tools: map[string]string{command.Tool: "connectors.manage"}},
		Account:   fileAccount(command)}, nil
}

func fileAccount(command ev1.FileCommand) *RecipeAccount {
	fields := RecipeFields(strings.Split(command.Fields, ","))
	if command.Format == "bytes" && len(fields) == 1 {
		fields[0].Kind, fields[0].Max = "bytes", 32768
	}
	return &RecipeAccount{ID: "file", Fields: fields}
}

type ConnectorPeerCall struct {
	Recipe          Recipe
	Binding         cv1.ConnectorBinding
	Tool, Inventory string
	Args            json.RawMessage
}

func CallConnectorPeer(ctx context.Context, client ev1.Client, call ConnectorPeerCall, key string) (json.RawMessage, error) {
	binding := ConnectorOperationBinding(call.Recipe, call.Binding, call.Tool)
	if ssh := call.Recipe.Launch.SSH; ssh != nil {
		return encodeCommandResult(client.SSHExec(ctx, ev1.SSHRequest{Command: *ssh, Binding: binding, Arguments: call.Args}, key))
	}
	if file := call.Recipe.Launch.File; file != nil {
		return encodeCommandResult(client.FileExec(ctx, ev1.FileExecReq{Command: *file, Binding: binding, Arguments: call.Args}, key))
	}
	res, err := client.RemoteMCP(ctx, ev1.RemoteReq{URL: call.Recipe.Source.Endpoint, SSE: call.Recipe.Launch.SSE, Inventory: call.Inventory,
		Authorization: call.Recipe.RemoteAuthorization(binding, false), Tool: call.Tool, Arguments: call.Args}, key)
	if err != nil {
		return nil, fmt.Errorf("call reviewed MCP endpoint: %w", err)
	}
	return res.Result, nil
}

func encodeCommandResult(res ev1.SSHResult, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, fmt.Errorf("call reviewed command: %w", err)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return nil, fmt.Errorf("encode reviewed command result: %w", err)
	}
	return raw, nil
}
