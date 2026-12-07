// recovery seals and opens installation backups without staging plaintext on disk.
package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"filippo.io/age"
	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 1 && args[0] == "catalog" {
		return catalogPins(os.Stdin, os.Stdout)
	}
	if len(args) == 2 && args[0] == "keygen" {
		return keygen(args[1])
	}
	if len(args) == 5 {
		switch args[0] {
		case "seal":
			return sealBundle(args[1], args[2], args[3], args[4])
		case "open":
			return openBundle(args[1], args[2], args[3], args[4])
		}
	}
	return fmt.Errorf("usage: recovery keygen DIR | seal DIRECTORY BUNDLE RECIPIENT SIGNING-KEY | open BUNDLE DIRECTORY IDENTITY TRUSTED-PUBLIC-KEY")
}

func catalogPins(in io.Reader, out io.Writer) error {
	var rows []struct {
		cv1.RecoveryPin
		Draft json.RawMessage
	}
	decoder := json.NewDecoder(io.LimitReader(in, 32<<20))
	if err := decoder.Decode(&rows); err != nil || !errors.Is(decoder.Decode(new(any)), io.EOF) {
		return fmt.Errorf("invalid recovered catalog")
	}
	pins := make([]cv1.RecoveryPin, 0, len(rows))
	for _, row := range rows {
		recipe, err := thv1.DecodeRecipe(row.Draft)
		if err != nil || recipe.Ref() != row.Recipe {
			continue
		}
		pin := row.RecoveryPin
		pin.Digest = cmp.Or(recipe.Digest, recipe.ContentDigest())
		pins = append(pins, pin)
	}
	if err := json.NewEncoder(out).Encode(pins); err != nil {
		return fmt.Errorf("write recovered catalog pins: %w", err)
	}
	return nil
}

func keygen(dir string) error {
	id, err := age.GenerateX25519Identity()
	if err != nil {
		return fmt.Errorf("generate recovery key: %w", err)
	}
	if err := writeNew(filepath.Join(dir, "identity"), []byte(id.String()+"\n")); err != nil {
		return err
	}
	return writeNew(filepath.Join(dir, "recipient"), []byte(id.Recipient().String()+"\n"))
}
