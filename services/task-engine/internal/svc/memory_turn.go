package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

func extractFinishedTurn(ctx context.Context, s *Server, run string) error {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := extractionSource(ctx, s.db, run)
	if err != nil || req.Run == "" {
		return err
	}
	req.Limits, err = extractionPolicy(ctx, s, req.Scope)
	if err != nil || req.Limits.ExtractTokens == 0 {
		return err
	}
	req.ModelToken, err = extractionModelToken(ctx, s, req)
	if err != nil {
		return err
	}
	token, err := s.toks.Token(ctx, "memory-hub")
	if err != nil {
		return fmt.Errorf("memory service token: %w", err)
	}
	client := mv1.Client{HTTP: httpapi.NewClient(s.deps.MemoryURL, token)}
	if _, err := client.Extract(ctx, req); err != nil {
		return fmt.Errorf("extract completed user turn: %w", err)
	}
	return nil
}

func extractionSource(ctx context.Context, db *sql.DB, run string) (mv1.ExtractReq, error) {
	var req mv1.ExtractReq
	err := db.QueryRowContext(ctx, `SELECT r.owner,r.space,r.id,j.id,j.input,j.conversation FROM runs r
		JOIN jobs j ON r.job=j.id WHERE r.id=$1 AND j.user_turn AND octet_length(j.input)<=4096
		AND EXISTS(SELECT 1 FROM fsm.machines m WHERE m.kind='run' AND m.id=r.id AND m.state='settled')`, run).
		Scan(&req.Owner, &req.Space, &req.Run, &req.Job, &req.Input, &req.Origin)
	if errors.Is(err, sql.ErrNoRows) || err == nil && strings.TrimSpace(req.Input) == "" {
		return mv1.ExtractReq{}, nil
	}
	if err != nil {
		return req, fmt.Errorf("read user turn source: %w", err)
	}
	return req, nil
}

func extractionPolicy(ctx context.Context, s *Server, scope mv1.Scope) (mv1.Limits, error) {
	client, err := s.spawnClient(ctx)
	if err != nil {
		return mv1.Limits{}, err
	}
	current, err := client.ResolveSpec(ctx, sv1.ResolveSpecReq{Space: scope.Space})
	if err != nil {
		return mv1.Limits{}, fmt.Errorf("resolve memory extraction policy: %w", err)
	}
	var spec struct {
		Config struct{ Memory mv1.Limits }
		Grants struct{ Allow []string }
	}
	if err := json.Unmarshal([]byte(current.Spec), &spec); err != nil {
		return mv1.Limits{}, fmt.Errorf("decode memory extraction policy: %w", err)
	}
	if current.Owner != scope.Owner || !slices.Contains(spec.Grants.Allow, "memory.capture") || !spec.Config.Memory.Valid() {
		return mv1.Limits{}, nil
	}
	return spec.Config.Memory, nil
}

func extractionModelToken(ctx context.Context, s *Server, req mv1.ExtractReq) (string, error) {
	token, err := s.toks.Token(ctx, "identity-hub")
	if err != nil {
		return "", fmt.Errorf("identity service token: %w", err)
	}
	result, err := s.identityClient(token).MintRunToken(ctx, idv1.MintRunTokenReq{
		Owner: req.Owner, Space: req.Space, Job: req.Job, Run: req.Run, UserTurn: true, Aud: []string{"model-gateway"}})
	if err != nil {
		return "", fmt.Errorf("mint model-only run token: %w", err)
	}
	return result.Token, nil
}
