package svc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/locale"
)

const skillPromptBytes = 4096

type skillSummary struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func skillPrompt(s *Server, ctx context.Context, r thv1.SkillPromptReq) (thv1.SkillPromptResp, error) {
	var out thv1.SkillPromptResp
	d, err := s.admit(ctx, r.Run, r.Digest, "skills", "skills_search")
	if err != nil {
		return out, err
	}
	if !d.allowed {
		return out, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	client, err := s.spawnClient(ctx)
	if err != nil {
		return out, err
	}
	inventory, err := client.SkillInventory(ctx, sv1.SkillInventoryReq{
		Owner: d.claims.Owner, Space: d.claims.Space, Digest: d.specDigest, Limit: 100,
	})
	if err != nil {
		return out, fmt.Errorf("read live skill catalog: %w", err)
	}
	out.Text, err = renderSkillPrompt(inventory)
	return out, err
}

func renderSkillPrompt(inventory sv1.SkillInventoryResp) (string, error) {
	if inventory.Total == 0 {
		return "", nil
	}
	heading := locale.T(locale.EN, "tool.skills.catalog", "revision", "")
	hint := locale.T(locale.EN, "tool.skills.search-hint")
	var list []string
	size := len(heading) + len(hint) + 2
	for _, item := range inventory.Packages {
		line, err := json.Marshal(skillSummary{Name: item.Name, Description: item.Description})
		if err != nil {
			return "", fmt.Errorf("encode skill summary: %w", err)
		}
		if size+len(line)+1 > skillPromptBytes {
			continue
		}
		list = append(list, string(line))
		size += len(line) + 1
	}
	out := heading + "\n" + strings.Join(list, "\n")
	if len(list) < inventory.Total {
		out += "\n" + hint
	}
	return out, nil
}

type skillSearchArguments struct {
	Query           *string `json:"query"`
	Offset          int     `json:"offset,omitempty"`
	Limit           int     `json:"limit,omitempty"`
	Source          string  `json:"source,omitempty"`
	CatalogRevision string  `json:"catalog_revision,omitempty"`
}

func invokeSkills(s *Server, ctx context.Context, c toolCall) (json.RawMessage, error) {
	client, err := s.spawnClient(ctx)
	if err != nil {
		return nil, err
	}
	scope := sv1.SkillInventoryReq{Owner: c.claims.Owner, Space: c.claims.Space, Digest: c.specDigest}
	var result any
	switch c.name {
	case "skills_search":
		var args skillSearchArguments
		if err := decodeSkillArguments(c.args, &args); err != nil {
			return nil, err
		}
		if args.Query == nil {
			return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		scope.Query, scope.Offset, scope.Limit = *args.Query, args.Offset, args.Limit
		scope.Source, scope.CatalogRevision = args.Source, args.CatalogRevision
		res, searchErr := client.SkillInventory(ctx, scope)
		result, err = map[string]any{"result": res.Packages, "total": res.Total, "next_offset": res.NextOffset, "catalog_revision": res.CatalogRevision, "skill_search": args}, searchErr
	case "skills_read", "skills_resource":
		result, err = skillToolContent(s, ctx, c, scope)
	case "skills_manage":
		return manageSkill(s, ctx, c, scope)
	default:
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if err != nil {
		return nil, fmt.Errorf("skill tool %s: %w", c.name, err)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("encode skill result: %w", err)
	}
	return raw, nil
}

func skillToolContent(s *Server, ctx context.Context, c toolCall, scope sv1.SkillInventoryReq) (any, error) {
	var req sv1.SkillResource
	if err := decodeSkillArguments(c.args, &req); err != nil {
		return nil, err
	}
	if (c.name == "skills_read" && (req.Path != "" || req.Offset != 0)) ||
		(c.name == "skills_resource" && (req.Path == "" || req.Revision == "")) {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	client, err := s.spawnClient(ctx)
	if err != nil {
		return nil, err
	}
	res, err := sv1.ReadSkillResource(client, ctx, sv1.SkillResourceReq{SkillInventoryReq: scope, SkillResource: req})
	if err != nil {
		return nil, fmt.Errorf("read skill content: %w", err)
	}
	req.Revision = res.Entry.Revision
	if c.name == "skills_read" {
		return renderSkillActivation(s, ctx, c, res, req)
	}
	content := map[string]any{"path": req.Path, "next_offset": res.NextOffset}
	if utf8.Valid(res.Data) {
		content["text"] = string(res.Data)
	} else {
		content["base64"] = res.Data
	}
	return map[string]any{"result": content, "skill_content": req}, nil
}

func renderSkillActivation(s *Server, ctx context.Context, c toolCall, res sv1.SkillResourceResp, ref sv1.SkillResource) (any, error) {
	text := string(res.Data)
	if ref.Name == guideSkillName {
		guide, err := currentSkillGuide(s, ctx, c, res.Capabilities)
		if err != nil {
			return nil, err
		}
		text += "\n\n" + guide
	}
	return map[string]any{"result": map[string]any{"markdown": text, "files": res.Files, "root": res.Root, "name": ref.Name, "revision": ref.Revision},
		"skill_content": ref}, nil
}

func manageSkill(s *Server, ctx context.Context, c toolCall, scope sv1.SkillInventoryReq) (json.RawMessage, error) {
	var change sv1.SkillEdit
	if err := decodeSkillArguments(c.args, &change); err != nil {
		return nil, err
	}
	if err := authorizeSkillFiles(s, ctx, c.specDigest, c.claims.Space, change.Action); err != nil {
		return nil, err
	}
	client, err := s.spawnClient(ctx)
	if err != nil {
		return nil, err
	}
	req := sv1.SkillChangeReq{SkillInventoryReq: scope, SkillEdit: change, Key: c.claims.Run + "/" + c.key}
	result, err := sv1.SkillChange(client, ctx, req)
	if err != nil {
		return nil, fmt.Errorf("prepare skill change: %w", err)
	}
	if result.Approval && !result.Applied {
		return confirmSkillChange(s, ctx, c, req, result)
	}
	return marshalSkillChange(result)
}

func confirmSkillChange(s *Server, ctx context.Context, c toolCall, req sv1.SkillChangeReq, result sv1.SkillChangeResp) (json.RawMessage, error) {
	change := req.SkillEdit
	action := "skill:" + change.Name + ":" + change.BaseRevision + ":" + result.Revision
	prompt := locale.T(locale.EN, "tool.skills.approve", "name", change.Name, "revision", result.Revision)
	approval, err := ownerreq.ApproveHumanAction(s.oreq, ctx, c.claims, action, prompt)
	if err != nil {
		return nil, fmt.Errorf("approve skill publication: %w", err)
	}
	if approval.State == "pending" {
		return ownerRequestResult(approval)
	}
	client, err := s.spawnClient(ctx)
	if err != nil {
		return nil, err
	}
	req.Expected = result.Revision
	result, err = sv1.SkillChange(client, ctx, req)
	if err != nil {
		return nil, fmt.Errorf("publish approved skill: %w", err)
	}
	return marshalSkillChange(result)
}

func authorizeSkillFiles(s *Server, ctx context.Context, digest, space, action string) error {
	need := ""
	switch action {
	case "install":
		need = "workspace.read"
	case "export":
		need = "workspace.write"
	default:
		return nil
	}
	doc, current, err := s.spec(ctx, space)
	if err != nil {
		return err
	}
	if digest != current || !slices.Contains(doc.Grants.Allow, need) {
		return herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return nil
}

func marshalSkillChange(result sv1.SkillChangeResp) (json.RawMessage, error) {
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("encode skill change: %w", err)
	}
	return raw, nil
}

func decodeSkillArguments(data []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return nil
}
