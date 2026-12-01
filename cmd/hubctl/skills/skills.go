package skills

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/letya999/h-hub/cmd/hubctl/operator"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/httpapi"
	"io"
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
	peer, err := operator.DelegatedClient(ctx, owner, space, "tool-hub")
	if err != nil {
		return nil, fmt.Errorf("skill client: %w", err)
	}
	return &thv1.Client{T: thv1.HTTP{C: peer}}, nil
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
