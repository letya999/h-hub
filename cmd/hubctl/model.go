package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/letya999/h-hub/cmd/hubctl/operator"
	mv1 "github.com/letya999/h-hub/contracts/model/v1"
)

func runModel(ctx context.Context, args []string, out io.Writer) error {
	const usage = "usage: hubctl model <usage|routes> <owner> <space>"
	if !validModelArgs(args) {
		return fmt.Errorf("%s", usage)
	}
	peer, err := operator.DelegatedClient(ctx, args[1], args[2], "model-gateway")
	if err != nil {
		return fmt.Errorf("model client: %w", err)
	}
	c := &mv1.Client{T: mv1.HTTP{C: peer}}
	return printModel(ctx, c, args[0], out)
}

func validModelArgs(args []string) bool {
	return len(args) == 3 && args[1] != "" && args[2] != "" &&
		(args[0] == "usage" || args[0] == "routes")
}

func printModel(ctx context.Context, c *mv1.Client, action string, out io.Writer) error {
	var result any
	var err error
	switch action {
	case "usage":
		result, err = c.Usage(ctx, mv1.UsageReq{})
	case "routes":
		result, err = c.Routes(ctx, mv1.RoutesReq{})
	}
	if err != nil {
		return fmt.Errorf("model %s: %w", action, err)
	}
	if err := json.NewEncoder(out).Encode(result); err != nil {
		return fmt.Errorf("write model %s: %w", action, err)
	}
	return nil
}
