package svc

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
)

const memorySearch = "memory_search"

func memoryClient(s *Server, ctx context.Context) (mv1.Client, error) {
	token, err := s.toks.Token(ctx, "memory-hub")
	if err != nil {
		return mv1.Client{}, fmt.Errorf("memory service token: %w", err)
	}
	return mv1.Client{HTTP: httpapi.NewClient(s.deps.MemoryURL, token)}, nil
}

func invokeMemory(s *Server, ctx context.Context, c toolCall) (json.RawMessage, error) {
	args := struct {
		mv1.Change
		Query string `json:"query"`
		Line  string `json:"line"`
	}{}
	if err := json.Unmarshal(c.args, &args); err != nil {
		return nil, herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err)
	}
	peer, err := memoryClient(s, ctx)
	if err != nil {
		return nil, err
	}
	scope := mv1.Scope{Owner: c.claims.Owner, Space: c.claims.Space}
	switch c.name {
	case memorySearch:
		if strings.TrimSpace(args.Query) == "" {
			return nil, herrors.New(herrors.CodeInvalid, "err.missing-input")
		}
		return memoryReferences(ctx, peer, mv1.RecallReq{Scope: scope, Query: args.Query})
	case "memory_remember":
		return rememberFact(ctx, s, peer, c, mv1.RememberReq{Scope: scope, Path: args.Path, Line: args.Line, Summary: args.Summary})
	}
	req := mv1.StageReq{Scope: scope, Change: args.Change, Job: c.claims.Job, Run: c.claims.Run, Limits: c.memory}
	key, err := req.IdempotencyKey()
	if err != nil {
		return nil, fmt.Errorf("identify memory change: %w", err)
	}
	proposal, err := peer.Stage(ctx, req, key)
	if err != nil {
		return nil, fmt.Errorf("stage memory: %w", err)
	}
	approval, err := ownerreq.ApproveHumanAction(s.oreq, ctx, c.claims, ownerreq.ActionProposal{
		Durable: true, Key: c.name + ":" + proposal.ID + ":" + proposal.Hash, Prompt: memoryPreview(locale.FromCode(c.language), req.Kind, proposal),
	})
	if err != nil {
		return nil, fmt.Errorf("request memory approval: %w", err)
	}
	return ownerRequestResult(approval)
}

func rememberFact(ctx context.Context, s *Server, peer mv1.Client, c toolCall, r mv1.RememberReq) (json.RawMessage, error) {
	r.Job, r.Run, r.UserTurn, r.Limits = c.claims.Job, c.claims.Run, c.claims.UserTurn, c.memory
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM memory_run_taint WHERE run=$1)`, r.Run).Scan(&r.Tainted); err != nil {
		return nil, fmt.Errorf("read external result provenance: %w", err)
	}
	key := fmt.Sprintf("remember:%x", sha256.Sum256(c.args))
	if _, err := peer.Remember(ctx, r, key); err != nil {
		return nil, fmt.Errorf("remember fact: %w", err)
	}
	return fmt.Appendf(nil, `{"saved":%t,"queued":%t}`, !r.Tainted, r.Tainted), nil
}

func memoryPreview(lang locale.Lang, kind string, p mv1.Proposal) string {
	key := "tool.memory.save"
	switch kind {
	case mv1.Replace:
		key = "tool.memory.replace"
	case mv1.Forget:
		key = "tool.memory.forget"
	}
	return locale.T(lang, key, "before", p.Before, "after", p.After)
}

func memoryReferences(ctx context.Context, peer mv1.Client, req mv1.RecallReq) (json.RawMessage, error) {
	res, err := peer.Recall(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("search memory: %w", err)
	}
	raw, err := json.Marshal(map[string][]string{"memory_refs": res.References()})
	if err != nil {
		return nil, fmt.Errorf("encode recall references: %w", err)
	}
	return raw, nil
}

func memoryContext(s *Server, ctx context.Context, req thv1.MemoryContextReq) (mv1.RecallResp, error) {
	a, err := s.admit(ctx, req.Run, req.Digest, "memory", memorySearch)
	if err != nil {
		return mv1.RecallResp{}, err
	}
	if !a.allowed {
		return mv1.RecallResp{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	peer, err := memoryClient(s, ctx)
	if err != nil {
		return mv1.RecallResp{}, err
	}
	res, err := peer.Recall(ctx, mv1.RecallReq{Scope: mv1.Scope{Owner: a.claims.Owner, Space: a.claims.Space}, Query: req.Query, Refs: req.Refs})
	if err != nil {
		return res, fmt.Errorf("resolve memory context: %w", err)
	}
	return res, nil
}

func publishMemoryAction(s *Server, ctx context.Context, a ownerreq.ApprovedAction) (string, error) {
	parts := strings.Split(a.Key, ":")
	if len(parts) != 3 || parts[0] != "memory_change" {
		return "", fmt.Errorf("invalid memory approval binding")
	}
	allowed, err := currentMemoryRight(ctx, s, a.Space, parts[0])
	if err != nil {
		return "", err
	}
	peer, err := memoryClient(s, ctx)
	if err != nil {
		return "", err
	}
	res, err := peer.Publish(ctx, mv1.PublishReq{Scope: mv1.Scope{Owner: a.Owner, Space: a.Space},
		Job: a.Job, Proposal: parts[1], Hash: parts[2], Approval: a.Request,
		StartBy: a.AcceptedAt.Add(mv1.StartWithin).Unix(), ExistingOnly: !allowed})
	if err == nil {
		if res.Erased {
			return "channel.memory-erased", nil
		}
		return "channel.memory-saved", nil
	}
	switch herrors.CodeOf(err) {
	case herrors.CodeUncertain:
		return "err.memory-uncertain", nil
	case herrors.CodeConflict, herrors.CodeNotFound, herrors.CodeForbidden, herrors.CodeInvalid:
		return "channel.memory-not-saved", nil
	default:
		return "", fmt.Errorf("publish confirmed memory: %w", err)
	}
}

func currentMemoryRight(ctx context.Context, s *Server, space, tool string) (bool, error) {
	spec, _, err := toolSpec(s, ctx, space, "memory")
	if err != nil {
		return false, err
	}
	catalog := spec.toolsCatalog()
	selected, err := catalog.selectedToolsets(spec.Tools)
	if err != nil {
		return false, err
	}
	allowed, _, _ := catalog.decideToolRights(selected, spec.granted(), "memory", tool)
	return allowed, nil
}
