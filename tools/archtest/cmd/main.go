package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/letya999/h-hub/tools/archtest"
)

func main() {
	tighten := flag.Bool("tighten", false, "print a patch that lowers line ceilings")
	flag.Parse()
	output, err := archtest.Budget(".", *tighten)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if _, err := fmt.Fprint(os.Stdout, output); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
