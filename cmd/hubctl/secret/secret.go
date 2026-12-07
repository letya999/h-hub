// Package secret implements the operator's thin credential writer:
// `hubctl secret set <name>` reads the value from stdin or
// --from-file, never argv or env, and posts it to credential-broker.
package secret

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/letya999/h-hub/cmd/hubctl/endpoints"
	"github.com/letya999/h-hub/cmd/hubctl/operator"
	credv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

const operatorKey = "/etc/hhub/keys/operator.key"

// Run dispatches the secret subcommands. in/out are injectable for
// tests; stdin is the real stream in production.
func Run(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: hubctl secret <set|list|snapshot>")
	}
	switch args[0] {
	case "set-skill":
		return setSkillCredential(ctx, args[1:], in, out)
	case "bind-skill":
		return bindSkill(ctx, args[1:])
	case "set":
		if len(args) < 2 {
			return fmt.Errorf("usage: hubctl secret set <name> [--from-file PATH]")
		}
		return set(ctx, args[1:], in, out)
	case "list":
		return list(ctx, out)
	case "snapshot":
		return snapshot(ctx, out)
	default:
		return fmt.Errorf("usage: hubctl secret <set|list|snapshot>")
	}
}

func brokerClient(owner, space, operation string) (*credv1.Client, error) {
	tok, tokenErr := operator.Token(owner, space, operation, "credential-broker", operatorKey)
	endpoint, endpointErr := endpoints.URL("credential-broker")
	if err := errors.Join(tokenErr, endpointErr); err != nil {
		return nil, fmt.Errorf("broker client: %w", err)
	}
	return &credv1.Client{T: credv1.HTTP{C: httpapi.NewClient(endpoint, tok)}}, nil
}

// list prints the registered connections — name, type, ref, newest
// version — never any value. Backup stores this listing so a restore
// drill can diff it against what the snapshot answers.
func list(ctx context.Context, out io.Writer) error {
	c, err := brokerClient("", "", "ListConnections")
	if err != nil {
		return err
	}
	res, err := c.ListConnections(ctx, credv1.ListConnectionsReq{})
	if err != nil {
		return fmt.Errorf("broker list: %w", err)
	}
	for _, conn := range res.Connections {
		if _, err := fmt.Fprintf(out, "%s %s %s %d\n", conn.Name, conn.Type, conn.Ref, conn.Version); err != nil {
			return fmt.Errorf("write credential metadata: %w", err)
		}
	}
	return nil
}

// snapshot asks the broker to VACUUM INTO a consistent encrypted copy
// inside its own volume; the backup job copies the sealed file out.
func snapshot(ctx context.Context, out io.Writer) error {
	c, err := brokerClient("", "", "Snapshot")
	if err != nil {
		return err
	}
	res, err := c.Snapshot(ctx, credv1.SnapshotReq{})
	if err != nil {
		return fmt.Errorf("broker snapshot: %w", err)
	}
	_, err = fmt.Fprintf(out, "%s\n", res.Path)
	return herrors.Context("write snapshot path", err)
}

func set(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	name := args[0]
	v, err := readArgsValue(args, in)
	if err != nil {
		return err
	}
	c, err := brokerClient("", "", "SetSecret")
	if err != nil {
		return err
	}
	res, err := c.SetSecret(ctx, credv1.SetSecretReq{Name: name, Value: v})
	if err != nil {
		return fmt.Errorf("broker set: %w", err)
	}
	_, err = fmt.Fprintf(out, "%s version %d\n", res.Ref, res.Version)
	return herrors.Context("write connection reference", err)
}

func readFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer io.ReadCloser(f).Close()
	b, err := io.ReadAll(io.LimitReader(f, httpapi.MaxBody))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return b, nil
}

func readArgsValue(args []string, in io.Reader) (string, error) {
	var value []byte
	var err error
	if len(args) == 1 {
		value, err = io.ReadAll(io.LimitReader(in, httpapi.MaxBody))
	} else if len(args) == 3 && args[1] == "--from-file" {
		value, err = readFile(args[2])
	} else {
		return "", fmt.Errorf("usage: hubctl secret set <name> [--from-file PATH]")
	}
	if err != nil {
		return "", fmt.Errorf("read value: %w", err)
	}
	v := strings.TrimRight(string(value), "\r\n")
	if v == "" {
		return "", fmt.Errorf("empty secret value")
	}
	return v, nil
}
