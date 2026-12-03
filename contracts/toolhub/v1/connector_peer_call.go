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
		return Recipe{}, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	return Recipe{Registry: "command", Name: name, Version: version, Transport: "adapter:trusted-cli",
		Packaging: RecipePackaging{Kind: "package", Lock: command.Digest}, Launch: RecipeLaunch{File: &command},
		Inventory:    RecipeInventory{Tools: map[string]string{command.Tool: "connectors.manage"}},
		Requirements: []RecipeRequirement{fileRequirement(command)}}, nil
}

func fileRequirement(command ev1.FileCommand) RecipeRequirement {
	fields := RecipeFields(strings.Split(command.Fields, ","))
	if command.Format == "bytes" && len(fields) == 1 {
		fields[0].Kind, fields[0].Max = "bytes", 32768
	}
	return RecipeRequirement{ID: "file", Scope: command.Scope(),
		Recipient: RecipeRecipient{Destination: command.Recipient(), Operation: command.Tool},
		Auth:      []RecipeAuth{{Kind: "static"}}, Fields: fields, Delivery: RecipeDelivery{Kind: "file"}}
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
	res, err := client.RemoteMCP(ctx, ev1.RemoteReq{URL: call.Recipe.Packaging.Endpoint, SSE: call.Recipe.Launch.SSE, Inventory: call.Inventory,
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
