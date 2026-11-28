package skills

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/letya999/h-hub/cmd/hubctl/endpoints"
	"github.com/letya999/h-hub/cmd/hubctl/operator"
	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

func Run(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) < 3 || len(args) > 5 {
		return fmt.Errorf("usage: hubctl skills <owner> <space> <harness-on|harness-off|discover|install|choose|hide|reset> [source|name] [folder|source]")
	}
	req, err := skillRequest(args, in)
	if err != nil {
		return err
	}
	client, err := ownerClient(ctx, args[0], args[1])
	if err != nil {
		return err
	}
	result, err := thv1.ChangeSkillSource(client, ctx, req)
	if err != nil {
		return fmt.Errorf("manage skill source: %w", err)
	}
	if err := json.NewEncoder(out).Encode(result); err != nil {
		return fmt.Errorf("write skill inventory: %w", err)
	}
	return nil
}

func ownerClient(ctx context.Context, owner, space string) (*thv1.Client, error) {
	token, tokenErr := operator.Token(owner, space, "tool-hub", "identity-hub", "/etc/hhub/keys/operator.key")
	identityEndpoint, identityErr := endpoints.URL("identity-hub")
	if err := errors.Join(tokenErr, identityErr); err != nil {
		return nil, fmt.Errorf("skill identity client: %w", err)
	}
	id := &idv1.Client{T: idv1.HTTP{C: httpapi.NewClient(identityEndpoint, token)}}
	delegated, actErr := id.ActAs(ctx, idv1.ActAsReq{Owner: owner, Space: space, Aud: "tool-hub"})
	toolEndpoint, toolErr := endpoints.URL("tool-hub")
	if err := errors.Join(actErr, toolErr); err != nil {
		return nil, fmt.Errorf("skill tool client: %w", err)
	}
	return &thv1.Client{T: thv1.HTTP{C: httpapi.NewClient(toolEndpoint, delegated.Token)}}, nil
}

func parseSourceArguments(args []string) thv1.SkillSourceReq {
	var values [5]string
	copy(values[:], args)
	req := thv1.SkillSourceReq{Space: values[1], Action: values[2]}
	switch req.Action {
	case "discover", "install":
		req.Source, req.Folder = values[3], values[4]
	default:
		req.Name, req.Source = values[3], values[4]
	}
	return req
}

func skillRequest(args []string, in io.Reader) (thv1.SkillSourceReq, error) {
	req := parseSourceArguments(args)
	if req.Action != "workspace" {
		return req, nil
	}
	var change struct {
		Edit     thv1.SkillEdit `json:"edit"`
		Key      string         `json:"key"`
		Revision string         `json:"revision,omitempty"`
	}
	decoder := json.NewDecoder(io.LimitReader(in, httpapi.MaxBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&change); err != nil {
		return req, fmt.Errorf("read workspace skill action: %w", err)
	}
	req.Edit, req.Key, req.Revision = &change.Edit, change.Key, change.Revision
	return req, nil
}
