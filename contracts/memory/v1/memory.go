// Package v1 is the service-only contract for governed memory.
package v1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/letya999/h-hub/shared/httpapi"
)

const (
	Capture  = "capture"
	Add      = "add"
	Replace  = "replace"
	Forget   = "forget"
	Remember = "remember"
	Move     = "move"
	Compact  = "compact"
	Purge    = "purge"
	// This bound keeps one result within the recall budget after JSON escaping.
	MaxText           = 480
	MaxResults        = 5
	RecallBudget      = 4096
	DocumentBudget    = 16 * 1024
	StartWithin       = 30 * time.Second
	PublicationWindow = 2 * time.Minute
)

type Scope struct {
	Owner string `json:"owner"`
	Space string `json:"space"`
}

type Limits struct {
	File          int `json:"file_bytes"`
	Vault         int `json:"vault_bytes"`
	Pinned        int `json:"pinned_bytes"`
	InboxDays     int `json:"inbox_days"`
	ExtractTokens int `json:"extract_tokens"`
}

func (l Limits) Valid() bool {
	return l.File > 0 && l.File <= 8192 && l.Vault >= l.File && l.Vault <= 1<<20 &&
		l.Pinned > 0 && l.Pinned <= l.Vault && l.InboxDays > 0 && l.InboxDays <= 90 &&
		l.ExtractTokens >= 0 && l.ExtractTokens <= 256
}

type Change struct {
	Kind    string `json:"kind"`
	Entry   string `json:"entry,omitempty"`
	Text    string `json:"text,omitempty"`
	Path    string `json:"path,omitempty"`
	Summary string `json:"summary,omitempty"`
	To      string `json:"to,omitempty"`
	Source  string `json:"source,omitempty"`
}

type RememberReq struct {
	Scope
	Job       string         `json:"job"`
	Run       string         `json:"run"`
	Origin    string         `json:"source_conversation,omitempty"`
	Path      string         `json:"path"`
	Line      string         `json:"line"`
	Summary   string         `json:"summary,omitempty"`
	UserTurn  bool           `json:"user_turn"`
	Tainted   bool           `json:"tainted"`
	Limits    Limits         `json:"limits"`
	Candidate CandidateProof `json:"candidate,omitzero"`
}

type CandidateProof struct {
	Topic     string `json:"topic"`
	Summary   string `json:"summary"`
	QuoteHash string `json:"quote_hash,omitempty"`
}

type ExtractReq struct {
	Scope
	Job        string `json:"job"`
	Run        string `json:"run"`
	Origin     string `json:"source_conversation,omitempty"`
	Input      string `json:"input"`
	ModelToken string `json:"model_token"`
	Limits     Limits `json:"limits"`
}

type ExtractResp struct {
	Accepted int    `json:"accepted"`
	State    string `json:"state"`
}

type StageReq struct {
	Scope
	Change
	Job       string         `json:"job"`
	Run       string         `json:"run"`
	Origin    string         `json:"source_conversation,omitempty"`
	Limits    Limits         `json:"limits,omitzero"`
	Candidate CandidateProof `json:"candidate,omitzero"`
}

type Proposal struct {
	ID           string `json:"id"`
	Hash         string `json:"hash"`
	Before       string `json:"before,omitempty"`
	After        string `json:"after,omitempty"`
	Deadline     int64  `json:"deadline"`
	Path         string `json:"path,omitempty"`
	To           string `json:"to,omitempty"`
	Summary      string `json:"summary,omitempty"`
	BaseRevision string `json:"base_revision,omitempty"`
	OtherFacts   int    `json:"other_facts,omitempty"`
}

type PublishReq struct {
	Scope
	Job          string `json:"job"`
	Proposal     string `json:"proposal"`
	Hash         string `json:"hash"`
	Approval     string `json:"approval"`
	StartBy      int64  `json:"start_by"`
	ExistingOnly bool   `json:"existing_only,omitempty"`
}

type PublishResp struct {
	Entry    string `json:"entry"`
	Revision string `json:"revision"`
	Erased   bool   `json:"erased,omitempty"`
	Purged   bool   `json:"purged,omitempty"`
}

type RecallReq struct {
	Scope
	Query     string   `json:"query,omitempty"`
	Refs      []string `json:"refs,omitempty"`
	Run       string   `json:"run,omitempty"`
	Path      string   `json:"path,omitempty"`
	Citations []string `json:"citations,omitempty"`
}

type Evidence struct {
	Entry    string `json:"entry"`
	Revision string `json:"revision"`
	Text     string `json:"text"`
	Job      string `json:"source_job"`
	Run      string `json:"source_run"`
	Origin   string `json:"source_conversation,omitempty"`
	Kind     string `json:"source_kind"`
	Path     string `json:"path,omitempty"`
}

type RecallResp struct {
	Results []Evidence `json:"results"`
	Topics  []Topic    `json:"topics,omitempty"`
	Pinned  []Document `json:"pinned,omitempty"`
	View    *Document  `json:"view,omitempty"`
}

type Topic struct {
	Path    string `json:"path"`
	Summary string `json:"summary"`
}

type Document struct {
	Topic
	Lines []string `json:"lines"`
}

// HistoryLink keeps tool history replayable without retaining fact text.
func (r RecallResp) HistoryLink() (json.RawMessage, error) {
	var link any = map[string][]string{"memory_refs": r.References()}
	if r.View != nil {
		link = map[string]string{"memory_path": r.View.Path}
	}
	raw, err := json.Marshal(link)
	if err != nil {
		return nil, fmt.Errorf("encode recall references: %w", err)
	}
	return raw, nil
}

type Client struct{ HTTP *httpapi.Client }

func (c Client) Stage(ctx context.Context, req StageReq, key string) (Proposal, error) {
	var out Proposal
	err := c.call(ctx, "Stage", req, &out, key)
	return out, err
}

func (c Client) Remember(ctx context.Context, req RememberReq, key string) (PublishResp, error) {
	var out PublishResp
	err := c.call(ctx, "Remember", req, &out, key)
	return out, err
}

func (c Client) Extract(ctx context.Context, req ExtractReq) (ExtractResp, error) {
	var out ExtractResp
	err := c.call(ctx, "Extract", req, &out, req.Run)
	return out, err
}

func (c Client) Publish(ctx context.Context, req PublishReq) (PublishResp, error) {
	var out PublishResp
	err := c.call(ctx, "Publish", req, &out, req.Approval)
	return out, err
}

func (c Client) Recall(ctx context.Context, req RecallReq) (RecallResp, error) {
	var out RecallResp
	err := c.call(ctx, "Recall", req, &out, "")
	return out, err
}

func (c Client) call(ctx context.Context, op string, req, resp any, key string) error {
	err := c.HTTP.DoLimit(ctx, httpapi.Call{Method: http.MethodPost, Path: "/v1/" + op,
		Req: req, Resp: resp, Limit: httpapi.MaxBody, Key: key})
	if err != nil {
		return fmt.Errorf("memory %s: %w", op, err)
	}
	return nil
}
