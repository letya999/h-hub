package v1

import (
	"context"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	"github.com/letya999/h-hub/shared/locale"
)

type MemoryContextReq struct {
	Run       string   `json:"run"`
	Digest    string   `json:"digest"`
	Query     string   `json:"query,omitempty"`
	Refs      []string `json:"refs,omitempty"`
	Path      string   `json:"path,omitempty"`
	Project   bool     `json:"project,omitempty"`
	Citations []string `json:"citations,omitempty"`
}

func (r MemoryContextReq) RecallFor(scope mv1.Scope, run string) mv1.RecallReq {
	recall := mv1.RecallReq{Scope: scope, Query: r.Query, Refs: r.Refs, Path: r.Path, Citations: r.Citations}
	if r.Project {
		recall.Run = run
	}
	return recall
}

func (c *Client) MemoryContext(ctx context.Context, req MemoryContextReq) (mv1.RecallResp, error) {
	var out mv1.RecallResp
	err := c.call(ctx, "MemoryContext", req, &out)
	return out, err
}

func MemoryPreview(lang locale.Lang, kind string, p mv1.Proposal) string {
	key := "tool.memory.save"
	switch (mv1.Change{Kind: kind}).Canonical().Kind {
	case mv1.Replace:
		key = "tool.memory.replace"
	case mv1.Forget:
		key = "tool.memory.forget"
	case mv1.Move:
		key = "tool.memory.move"
	case mv1.Purge:
		key = "tool.memory.purge"
	}
	prompt := locale.T(lang, key, "before", p.Before, "after", p.After, "from", p.Path, "to", p.To)
	if p.To == "" && p.Path != "" {
		prompt += "\n\n" + p.Path
	}
	if p.Summary != "" {
		prompt += "\n\n" + p.Summary
	}
	if p.OtherFacts > 0 {
		prompt += "\n\n" + locale.T(lang, "tool.memory.purge-overflow", "count", p.OtherFacts)
	}
	return prompt
}

func MemoryChange(scope mv1.Scope, change mv1.Change, run idv1.RunClaims, limits mv1.Limits) mv1.StageReq {
	if change.Kind == mv1.Purge && change.Source == "conversation:current" {
		change.Source = "conversation:" + run.Conversation
	}
	return mv1.StageReq{Scope: scope, Change: change, Job: run.Job, Run: run.Run, Origin: run.Conversation, Limits: limits}
}
