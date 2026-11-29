// probe-passport enables scripted skill execution in a restored probe space.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/letya999/h-hub/cmd/hubctl/endpoints"
	"github.com/letya999/h-hub/cmd/hubctl/operator"
	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: probe-passport OWNER SPACE")
		os.Exit(2)
	}
	if err := configure(context.Background(), os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func configure(ctx context.Context, owner, space string) error {
	spawn, err := spawnClient(ctx, owner, space)
	if err != nil {
		return err
	}
	layers := []struct{ role, docs string }{
		{"platform", `{"tools":{"core":["probe","ownerreq","skills","terminal"],"extended":[]}}`},
		{"user", `{"config":{"approvals":{"mode":"auto"}},"grants":{"allow":["tools.use","workspace.read","skills.read","terminal.exec"]}}`},
	}
	for _, layer := range layers {
		if _, err := spawn.SubmitLayers(ctx, sv1.SubmitLayersReq{
			Space: space, Role: layer.role, Docs: json.RawMessage(layer.docs),
		}); err != nil {
			return fmt.Errorf("set probe passport %s: %w", layer.role, err)
		}
	}
	p, err := spawn.Preview(ctx, sv1.PreviewReq{Space: space})
	if err != nil {
		return fmt.Errorf("preview probe passport: %w", err)
	}
	if _, err := spawn.Activate(ctx, sv1.ActivateReq{Space: space, Base: p.Base, Candidate: p.Candidate}); err != nil {
		return fmt.Errorf("activate probe passport: %w", err)
	}
	return nil
}

func spawnClient(ctx context.Context, owner, space string) (*sv1.Client, error) {
	const target = "spawn-controller"
	identity, err := endpoints.URL("identity-hub")
	if err != nil {
		return nil, fmt.Errorf("probe identity endpoint: %w", err)
	}
	tok, err := operator.Token(owner, space, target, "identity-hub", "/etc/hhub/keys/operator.key")
	if err != nil {
		return nil, fmt.Errorf("delegate probe owner: %w", err)
	}
	id := &idv1.Client{T: idv1.HTTP{C: httpapi.NewClient(identity, tok)}}
	as, err := id.ActAs(ctx, idv1.ActAsReq{Owner: owner, Space: space, Aud: target})
	if err != nil {
		return nil, fmt.Errorf("act as probe owner: %w", err)
	}
	spawn, err := endpoints.URL(target)
	if err != nil {
		return nil, fmt.Errorf("probe spawn endpoint: %w", err)
	}
	return &sv1.Client{T: sv1.HTTP{C: httpapi.NewClient(spawn, as.Token)}}, nil
}
