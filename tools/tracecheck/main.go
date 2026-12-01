package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/letya999/h-hub/tools/gates"
)

func main() {
	selected := flag.String("selected", "", "file containing scenarios expected from the selected jobs")
	flag.Parse()
	if err := check(flag.Args(), *selected); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func check(paths []string, selected string) error {
	if len(paths) == 0 {
		return fmt.Errorf("tracecheck requires one or more go-test JSON reports")
	}
	var reports []io.Reader
	for _, file := range paths {
		f, err := os.Open(file)
		if err != nil {
			return fmt.Errorf("read proof report %s: %w", file, err)
		}
		defer f.Close() //nolint:errcheck // read-only input
		reports = append(reports, f)
	}
	if selected != "" {
		return checkSelected(selected, io.MultiReader(reports...))
	}
	if err := gates.TraceExecuted(".", io.MultiReader(reports...)); err != nil {
		return fmt.Errorf("verify full evidence: %w", err)
	}
	return nil
}

func checkSelected(path string, reports io.Reader) error {
	names, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read expected scenarios: %w", err)
	}
	selected := map[string]bool{}
	for _, name := range strings.Fields(string(names)) {
		selected[name] = true
	}
	if len(selected) == 0 {
		return fmt.Errorf("expected scenario list is empty")
	}
	if err := gates.TraceSelected(".", reports, selected); err != nil {
		return fmt.Errorf("verify selected evidence: %w", err)
	}
	return nil
}
