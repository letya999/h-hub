package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/letya999/h-hub/cmd/hubctl/endpoints"
	"github.com/letya999/h-hub/cmd/hubctl/operator"
	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

func Run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 4 || args[0] != "tidy" {
		return fmt.Errorf("usage: hubctl memory tidy <owner> <space> <conversation>")
	}
	req := mv1.TidyReq{Scope: mv1.Scope{Owner: args[1], Space: args[2]}, Conversation: args[3]}
	if !req.Valid() {
		return fmt.Errorf("tidy requires a valid owner, space and conversation")
	}
	client, err := tidyClient(req.Scope)
	if err != nil {
		return err
	}
	result, err := client.Tidy(ctx, req)
	if err != nil {
		return fmt.Errorf("tidy vault: %w", err)
	}
	if err := json.NewEncoder(out).Encode(result); err != nil {
		return fmt.Errorf("write tidy report: %w", err)
	}
	return nil
}

func tidyClient(scope mv1.Scope) (mv1.Client, error) {
	token, tokenErr := operator.Token(scope.Owner, scope.Space, "Tidy", "memory-hub", "/etc/hhub/keys/operator.key")
	url, urlErr := endpoints.URL("memory-hub")
	if err := errors.Join(tokenErr, urlErr); err != nil {
		return mv1.Client{}, fmt.Errorf("tidy client: %w", err)
	}
	return mv1.Client{HTTP: httpapi.NewClientTimeout(url, token, 58*time.Second)}, nil
}
