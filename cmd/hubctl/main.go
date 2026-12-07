// hubctl is the thin operator CLI (rule 10). Only the install package
// commands open Postgres; everything else is a contract client.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/letya999/h-hub/cmd/hubctl/chat"
	"github.com/letya999/h-hub/cmd/hubctl/install"
	"github.com/letya999/h-hub/cmd/hubctl/job"
	"github.com/letya999/h-hub/cmd/hubctl/memory"
	"github.com/letya999/h-hub/cmd/hubctl/recipe"
	"github.com/letya999/h-hub/cmd/hubctl/secret"
	"github.com/letya999/h-hub/cmd/hubctl/skills"
	"github.com/letya999/h-hub/cmd/hubctl/user"
)

const usage = "usage: hubctl init|doctor|job|user|chat|secret|skills|recipe|model|memory ..."

func main() {
	os.Exit(run(os.Args))
}

func stderr(a ...any) {
	fmt.Fprintln(os.Stderr, a...)
}

func run(args []string) int {
	if len(args) < 2 {
		stderr(usage)
		return 2
	}
	ctx := context.Background()
	if args[1] == "init" || args[1] == "doctor" {
		return runInstall(ctx, args)
	}
	err, ok := runCommand(ctx, args[1], args[2:])
	if !ok {
		stderr(usage)
		return 2
	}
	if err != nil {
		stderr(err)
		return 1
	}
	return 0
}

func runCommand(ctx context.Context, command string, args []string) (error, bool) {
	var err error
	switch command {
	case "job":
		err = job.Run(ctx, args, os.Stdout)
	case "user":
		err = user.Run(ctx, args, os.Stdout)
	case "chat":
		err = chat.Run(ctx, args, os.Stdout)
	case "secret":
		err = secret.Run(ctx, args, os.Stdin, os.Stdout)
	case "skills":
		err = skills.Run(ctx, args, os.Stdin, os.Stdout)
	case "recipe":
		err = recipe.Run(ctx, args, os.Stdout)
	case "model":
		err = runModel(ctx, args, os.Stdout)
	case "memory":
		err = memory.Run(ctx, args, os.Stdout)
	default:
		return nil, false
	}
	if err != nil {
		return fmt.Errorf("%s: %w", command, err), true
	}
	return nil, true
}

func runInstall(ctx context.Context, args []string) int {
	if len(args) != 2 {
		stderr("usage: hubctl " + args[1])
		return 2
	}
	cfg, err := install.Env()
	if err != nil {
		stderr(err)
		return 2
	}
	if args[1] == "init" {
		err = install.Init(ctx, cfg, os.Stdout)
	} else {
		err = install.Doctor(ctx, cfg, os.Stdout)
	}
	if err != nil {
		stderr(err)
		return 1
	}
	return 0
}
