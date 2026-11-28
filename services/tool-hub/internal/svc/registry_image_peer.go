package svc

import (
	"context"
	"fmt"
	"io"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

func readRegistryImage(s *Server, ctx context.Context, source string, consume func(io.Reader) error) (string, error) {
	token, err := s.toks.Token(ctx, "spawn-controller")
	if err != nil {
		return "", err
	}
	client := httpapi.NewClientTimeout(s.deps.SpawnURL, token, 30*time.Second)
	pin, err := sv1.ReadSkillImage(client, ctx, source, consume)
	if err != nil {
		return "", fmt.Errorf("request pinned image archive: %w", err)
	}
	return pin, nil
}
