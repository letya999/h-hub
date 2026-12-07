// Command descriptor validates deploy/descriptor.yaml and renders,
// checks or prints deployment topology.
package main

import (
	"bytes"
	"fmt"
	"os"

	"github.com/letya999/h-hub/internal/descriptor"
)

const (
	descPath    = "deploy/descriptor.yaml"
	composePath = "deploy/compose.yaml"
)

func main() {
	os.Exit(run(os.Args))
}

func stderr(a ...any) {
	fmt.Fprintln(os.Stderr, a...)
}

const usage = "usage: descriptor generate|check|endpoints|storage|skill-projections|memory-vault|catalog-sources|web-search"

func run(args []string) int {
	if len(args) != 2 {
		stderr(usage)
		return 2
	}
	switch args[1] {
	case "generate", "check":
	case "endpoints", "storage", "skill-projections", "memory-vault", "catalog-sources", "web-search":
		return topologyValue(args[1])
	default:
		stderr(usage)
		return 2
	}
	gen, err := build(descPath)
	if err != nil {
		stderr(err)
		return 1
	}
	if args[1] == "generate" {
		if err := os.WriteFile(composePath, gen, 0o644); err != nil {
			stderr(err)
			return 1
		}
		return 0
	}
	return compare(gen)
}

func topologyValue(kind string) int {
	f, err := descriptor.Load(descPath)
	if err != nil {
		stderr(err)
		return 1
	}
	if kind == "endpoints" {
		fmt.Println(f.Endpoints().String())
		return 0
	}
	value := f.Storage
	if kind == "skill-projections" {
		value = f.SkillProjections
	}
	if kind == "memory-vault" {
		value = f.MemoryVault
	}
	if kind == "catalog-sources" {
		value = f.CatalogSources.Encode
	}
	if kind == "web-search" {
		value = f.WebSearch.Encode
	}
	raw, err := value()
	if err != nil {
		stderr(err)
		return 1
	}
	fmt.Println(raw)
	return 0
}

func build(path string) ([]byte, error) {
	f, err := descriptor.Load(path)
	if err != nil {
		return nil, fmt.Errorf("descriptor: %w", err)
	}
	if err := f.EdgeTargets(); err != nil {
		return nil, fmt.Errorf("descriptor: %w", err)
	}
	out, err := f.Compose()
	if err != nil {
		return nil, fmt.Errorf("descriptor: %w", err)
	}
	return out, nil
}

func compare(gen []byte) int {
	cur, err := os.ReadFile(composePath)
	if err != nil || !bytes.Equal(cur, gen) {
		stderr("deploy/compose.yaml is stale: run tools/descriptor generate")
		return 1
	}
	return 0
}
