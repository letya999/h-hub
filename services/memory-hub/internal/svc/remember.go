package svc

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func (v *vaultStorage) prepareFiles(p proposal, before string) error {
	files, err := v.publishedFiles(p.Scope)
	if err != nil {
		return err
	}
	edits, err := memoryEdits(files, p, before)
	if err != nil {
		return herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err)
	}
	if err := applyEdits(files, edits, budgetFor(p)); err != nil {
		return herrors.Wrap(herrors.CodeInvalid, "err.memory-budget", err)
	}
	return nil
}

func (v *vaultStorage) publishedFiles(scope mv1.Scope) (_ map[string]string, retErr error) {
	repo, err := openVault(v.root, vaultName(scope))
	if errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errVaultDocument) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { retErr = errors.Join(retErr, repo.Close()) }()
	head, err := repo.Head()
	if err != nil {
		return nil, err
	}
	return repo.Files(head, vaultReadBudget)
}

func (s *Server) stageProposal(ctx context.Context, req mv1.StageReq, key string) (mv1.Proposal, error) {
	req.Change = req.Canonical()
	if !publicMemoryEdit(req.Change) || req.Candidate != (mv1.CandidateProof{}) {
		return mv1.Proposal{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return s.stage(ctx, req, key)
}

func publicMemoryEdit(c mv1.Change) bool {
	if c.Kind == mv1.Purge {
		return true
	}
	if c.Summary != "" && !validText(c.Summary, 120) {
		return false
	}
	switch c.Kind {
	case mv1.Add:
		return c.To == "" && approvedAdd(c)
	case mv1.Move:
		return c.Path == "" && approvedTopic(c.To)
	case mv1.Replace, mv1.Forget:
		return c.Path == "" && c.To == "" && c.Summary == ""
	default:
		return false
	}
}

func approvedAdd(c mv1.Change) bool {
	if c.Path == "" {
		return c.Summary == ""
	}
	return approvedTopic(c.Path) && validText(c.Text, 280)
}

func approvedTopic(path string) bool {
	return validVaultPath(path) && !strings.HasPrefix(path, "inbox/") && !strings.HasPrefix(path, "notes/fact-")
}

func (s *Server) remember(ctx context.Context, req mv1.RememberReq, key string) (mv1.PublishResp, error) {
	if !req.UserTurn || strings.HasPrefix(req.Path, "pinned/") || strings.HasPrefix(req.Path, "inbox/") {
		return mv1.PublishResp{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	if !approvedTopic(req.Path) || !validText(req.Line, 280) || (req.Summary != "" && !validText(req.Summary, 120)) {
		return mv1.PublishResp{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if !req.Limits.Valid() {
		return mv1.PublishResp{}, herrors.New(herrors.CodeInvalid, "err.memory-budget")
	}
	change := mv1.Change{Kind: mv1.Remember, Text: req.Line, Path: req.Path, Summary: req.Summary}
	if req.Tainted {
		change.Path = "inbox/" + s.clock.Now().UTC().Format("2006-01-02") + ".md"
		change.Summary = "Candidates"
	}
	unlock := s.vault.lockCapture(req.Scope)
	defer unlock()
	draft, err := s.stage(ctx, mv1.StageReq{Scope: req.Scope, Job: req.Job, Run: req.Run, Origin: req.Origin,
		Change: change, Limits: req.Limits, Candidate: req.Candidate}, key)
	if err != nil {
		return mv1.PublishResp{}, err
	}
	approval := digest("memory-capture\x00" + draft.ID)
	return s.publish(ctx, mv1.PublishReq{Scope: req.Scope, Job: req.Job, Proposal: draft.ID,
		Hash: draft.Hash, Approval: approval, StartBy: s.clock.Now().Add(mv1.StartWithin).Unix()}, approval)
}

func appendFact(raw string, p proposal) (string, error) {
	doc := vaultDocument{Summary: p.Summary}
	if raw != "" {
		var err error
		doc, err = parseVaultFile(raw)
		if err != nil {
			return "", err
		}
		if p.Summary != "" && p.Summary != doc.Summary {
			return "", errVaultDocument
		}
	}
	if slices.Contains(doc.Lines, p.Text) {
		return raw, nil
	}
	doc.Lines = append(doc.Lines, p.Text)
	return doc.Encode()
}

func factID(file, line string) string { return digest(file + "\x00" + line) }

func factIndex(doc vaultDocument, hash string) int {
	return slices.IndexFunc(doc.Lines, func(line string) bool { return digest(line) == hash })
}

func changeFact(raw, hash, replacement string) (string, error) {
	doc, err := parseVaultFile(raw)
	if err != nil {
		return "", err
	}
	i := factIndex(doc, hash)
	if i < 0 {
		return "", errVaultStale
	}
	if replacement != "" {
		if doc.Lines[i] != replacement && slices.Contains(doc.Lines, replacement) {
			return "", errVaultDocument
		}
		doc.Lines[i] = replacement
	} else {
		if strings.Contains(doc.Summary, doc.Lines[i]) {
			doc.Summary = "Notes"
		}
		doc.Lines = slices.Delete(doc.Lines, i, i+1)
	}
	if len(doc.Lines) == 0 {
		return "", nil
	}
	return doc.Encode()
}

func matchRemember(p proposal, r mv1.StageReq) (proposal, error) {
	r.Entry = p.Entry
	p.Text = r.Text
	hash, err := bindingDigest(p)
	if err != nil {
		return proposal{}, err
	}
	if p.StageReq != r || hash != p.Hash {
		return proposal{}, herrors.New(herrors.CodeConflict, "err.request-closed")
	}
	return p, nil
}
